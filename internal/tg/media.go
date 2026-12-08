package tg

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/singleflight"

	tgcrypto "tg-dirl/internal/crypto"
)

var (
	ErrUnsupportedMedia = errors.New("message does not contain downloadable media")
	ErrMessageNotFound  = errors.New("message not found in log channel")
)

const metaCacheTTL = 60 * time.Minute

// FileMeta describes a downloadable Telegram file stored in LOG_CHANNEL or a multi-source archive channel.
type FileMeta struct {
	ChannelID     int64
	MsgID         int
	DocID         int64
	FileName      string
	Size          int64
	MimeType      string
	DCID          int
	ModTime       time.Time
	DurationSec   int
	Width         int
	Height        int
	GroupedID     int64
	Caption       string
	Location      tg.InputFileLocationClass
	ThumbLocation tg.InputFileLocationClass
	InlineThumb   []byte
	ETag          string
}

type metaCacheKey struct {
	ChannelID int64
	MsgID     int
	WorkerID  string
}

type cachedMeta struct {
	meta      *FileMeta
	expiresAt time.Time
}

// MediaResolver resolves and caches FileMeta per (msgID, workerID),
// using singleflight to coalesce concurrent metadata lookups from multi-connection downloaders.
type MediaResolver struct {
	pool  *Pool
	cache *lru.Cache[metaCacheKey, cachedMeta]
	sf    singleflight.Group
	mu    sync.Mutex
}

// NewMediaResolver creates a MediaResolver backed by pool.
func NewMediaResolver(pool *Pool) *MediaResolver {
	cache, _ := lru.New[metaCacheKey, cachedMeta](8192)
	return &MediaResolver{
		pool:  pool,
		cache: cache,
	}
}

// WarmInChannel pre-populates cached FileMeta for (channelID, msgID) on primary worker if not already cached.
func (r *MediaResolver) WarmInChannel(ctx context.Context, channelID int64, msgID int) {
	if r == nil || r.pool == nil || msgID <= 0 {
		return
	}
	w := r.pool.Primary()
	if w == nil || !w.healthy.Load() {
		return
	}
	key := metaCacheKey{ChannelID: channelID, MsgID: msgID, WorkerID: w.ID}
	r.mu.Lock()
	if entry, ok := r.cache.Get(key); ok && time.Now().Before(entry.expiresAt) {
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	_, _ = r.GetForWorkerInChannel(ctx, channelID, msgID, w)
}

// Prime inserts a freshly extracted FileMeta into the primary worker's cache.
func (r *MediaResolver) Prime(meta *FileMeta) {
	if r == nil || r.pool == nil || r.pool.Primary() == nil {
		return
	}
	r.PrimeForWorker(meta, r.pool.Primary().ID)
}

// PrimeForWorker inserts FileMeta scoped to workerID into the cache.
func (r *MediaResolver) PrimeForWorker(meta *FileMeta, workerID string) {
	if r == nil || r.cache == nil || meta == nil || meta.MsgID <= 0 || workerID == "" {
		return
	}
	r.mu.Lock()
	r.cache.Add(metaCacheKey{ChannelID: meta.ChannelID, MsgID: meta.MsgID, WorkerID: workerID}, cachedMeta{
		meta:      meta,
		expiresAt: time.Now().Add(metaCacheTTL),
	})
	r.mu.Unlock()
}

// Invalidate removes msgID from workerID's cache (or primary if empty).
func (r *MediaResolver) Invalidate(msgID int, workerID string) {
	r.InvalidateInChannel(0, msgID, workerID)
}

// InvalidateInChannel removes (channelID, msgID) from workerID's cache.
func (r *MediaResolver) InvalidateInChannel(channelID int64, msgID int, workerID string) {
	if r == nil || r.cache == nil {
		return
	}
	if workerID == "" && r.pool != nil && r.pool.Primary() != nil {
		workerID = r.pool.Primary().ID
	}
	r.mu.Lock()
	r.cache.Remove(metaCacheKey{ChannelID: channelID, MsgID: msgID, WorkerID: workerID})
	r.mu.Unlock()
}

// Get returns FileMeta from LOG_CHANNEL (channelID = 0).
func (r *MediaResolver) Get(ctx context.Context, msgID int) (*FileMeta, error) {
	return r.GetInChannel(ctx, 0, msgID)
}

// GetInChannel resolves FileMeta for (channelID, msgID) across available healthy workers.
func (r *MediaResolver) GetInChannel(ctx context.Context, channelID int64, msgID int) (*FileMeta, error) {
	if msgID <= 0 {
		return nil, ErrMessageNotFound
	}
	candidates := r.pool.MetaCandidates()
	if len(candidates) == 0 {
		return nil, errors.New("no healthy workers initialized")
	}

	now := time.Now()
	r.mu.Lock()
	for _, w := range candidates {
		key := metaCacheKey{ChannelID: channelID, MsgID: msgID, WorkerID: w.ID}
		if entry, ok := r.cache.Get(key); ok && now.Before(entry.expiresAt) {
			r.mu.Unlock()
			return entry.meta, nil
		}
	}
	r.mu.Unlock()

	var lastErr error
	for _, w := range candidates {
		meta, err := r.GetForWorkerInChannel(ctx, channelID, msgID, w)
		if err == nil {
			return meta, nil
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, ErrUnsupportedMedia) {
			return nil, err
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrMessageNotFound
}

// GetForWorker returns cached FileMeta scoped to worker for LOG_CHANNEL.
func (r *MediaResolver) GetForWorker(ctx context.Context, msgID int, worker *Worker) (*FileMeta, error) {
	return r.GetForWorkerInChannel(ctx, 0, msgID, worker)
}

// GetForWorkerInChannel returns cached FileMeta scoped to (channelID, worker) or queries Telegram.
func (r *MediaResolver) GetForWorkerInChannel(ctx context.Context, channelID int64, msgID int, worker *Worker) (*FileMeta, error) {
	if msgID <= 0 {
		return nil, ErrMessageNotFound
	}
	if worker == nil {
		return nil, errors.New("worker is nil")
	}

	key := metaCacheKey{ChannelID: channelID, MsgID: msgID, WorkerID: worker.ID}
	r.mu.Lock()
	if entry, ok := r.cache.Get(key); ok && time.Now().Before(entry.expiresAt) {
		r.mu.Unlock()
		return entry.meta, nil
	}
	r.mu.Unlock()

	return r.fetchForWorkerInChannel(ctx, channelID, msgID, worker)
}

// RefreshForWorker invalidates worker's cached FileMeta and fetches a fresh FileReference from Telegram.
func (r *MediaResolver) RefreshForWorker(ctx context.Context, msgID int, worker *Worker) (*FileMeta, error) {
	return r.RefreshForWorkerInChannel(ctx, 0, msgID, worker)
}

// RefreshForWorkerInChannel refreshes cached FileMeta for (channelID, msgID, worker).
func (r *MediaResolver) RefreshForWorkerInChannel(ctx context.Context, channelID int64, msgID int, worker *Worker) (*FileMeta, error) {
	if worker == nil {
		return nil, errors.New("worker is nil")
	}
	r.InvalidateInChannel(channelID, msgID, worker.ID)
	return r.fetchForWorkerInChannel(ctx, channelID, msgID, worker)
}

func (r *MediaResolver) fetchForWorkerInChannel(ctx context.Context, channelID int64, msgID int, worker *Worker) (*FileMeta, error) {
	sfKey := fmt.Sprintf("meta:%s:%d:%d", worker.ID, channelID, msgID)
	v, err, _ := r.sf.Do(sfKey, func() (any, error) {
		cacheKey := metaCacheKey{ChannelID: channelID, MsgID: msgID, WorkerID: worker.ID}
		r.mu.Lock()
		if entry, ok := r.cache.Get(cacheKey); ok && time.Now().Before(entry.expiresAt) {
			r.mu.Unlock()
			return entry.meta, nil
		}
		r.mu.Unlock()

		ch, chErr := worker.ResolveChannel(ctx, channelID)
		if chErr != nil {
			return nil, chErr
		}

		res, err := worker.API.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
			Channel: ch,
			ID:      []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}},
		})
		if err != nil {
			return nil, fmt.Errorf("channels.getMessages(%d,%d) on %s: %w", channelID, msgID, worker.ID, err)
		}

		msg, ok := extractMessageByID(res, msgID)
		if !ok {
			return nil, ErrMessageNotFound
		}

		meta, err := ExtractFileMeta(msg)
		if err != nil {
			return nil, err
		}
		meta.ChannelID = channelID

		r.PrimeForWorker(meta, worker.ID)
		return meta, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*FileMeta), nil
}

func extractMessageByID(res tg.MessagesMessagesClass, msgID int) (*tg.Message, bool) {
	var msgs []tg.MessageClass
	switch v := res.(type) {
	case *tg.MessagesMessages:
		msgs = v.Messages
	case *tg.MessagesMessagesSlice:
		msgs = v.Messages
	case *tg.MessagesChannelMessages:
		msgs = v.Messages
	default:
		return nil, false
	}

	for _, m := range msgs {
		msg, ok := m.(*tg.Message)
		if ok && msg.ID == msgID {
			return msg, true
		}
	}
	return nil, false
}

// ExtractFileMeta extracts downloadable FileMeta from a Telegram message.
func ExtractFileMeta(msg *tg.Message) (*FileMeta, error) {
	if msg == nil || msg.Media == nil {
		return nil, ErrUnsupportedMedia
	}

	switch media := msg.Media.(type) {
	case *tg.MessageMediaDocument:
		docClass, ok := media.GetDocument()
		if (!ok || docClass == nil) && media.Document != nil {
			docClass = media.Document
			ok = true
		}
		if !ok || docClass == nil {
			return nil, ErrUnsupportedMedia
		}
		doc, ok := docClass.AsNotEmpty()
		if !ok {
			return nil, ErrUnsupportedMedia
		}
		mimeType := strings.TrimSpace(doc.MimeType)
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		name, width, height, durationSec := extractDocumentInfo(msg.ID, doc, mimeType, media)
		thumbLoc, inlineThumb := extractDocumentThumb(doc)
		modTS := doc.Date
		if modTS <= 0 {
			modTS = msg.Date
		}
		modTime := time.Unix(int64(modTS), 0).UTC()
		if modTS <= 0 {
			modTime = time.Now().UTC()
		}
		return &FileMeta{
			MsgID:         msg.ID,
			DocID:         doc.ID,
			FileName:      name,
			Size:          doc.Size,
			MimeType:      mimeType,
			DCID:          doc.DCID,
			ModTime:       modTime,
			DurationSec:   durationSec,
			Width:         width,
			Height:        height,
			GroupedID:     msg.GroupedID,
			Caption:       msg.Message,
			Location:      doc.AsInputDocumentFileLocation(""),
			ThumbLocation: thumbLoc,
			InlineThumb:   inlineThumb,
			ETag:          fmt.Sprintf(`"tg-%d-%d-%d"`, msg.ID, doc.ID, doc.Size),
		}, nil

	case *tg.MessageMediaPhoto:
		photoClass, ok := media.GetPhoto()
		if (!ok || photoClass == nil) && media.Photo != nil {
			photoClass = media.Photo
			ok = true
		}
		if !ok || photoClass == nil {
			return nil, ErrUnsupportedMedia
		}
		photo, ok := photoClass.AsNotEmpty()
		if !ok {
			return nil, ErrUnsupportedMedia
		}
		thumbType, size := bestPhotoSize(photo.Sizes)
		if thumbType == "" || size <= 0 {
			return nil, ErrUnsupportedMedia
		}
		modTS := photo.Date
		if modTS <= 0 {
			modTS = msg.Date
		}
		modTime := time.Unix(int64(modTS), 0).UTC()
		if modTS <= 0 {
			modTime = time.Now().UTC()
		}
		return &FileMeta{
			MsgID:         msg.ID,
			DocID:         -photo.ID,
			FileName:      fmt.Sprintf("photo_%d.jpg", msg.ID),
			Size:          size,
			MimeType:      "image/jpeg",
			DCID:          photo.DCID,
			ModTime:       modTime,
			GroupedID:     msg.GroupedID,
			Caption:       msg.Message,
			Location:      photo.AsInputPhotoFileLocation(thumbType),
			ThumbLocation: photo.AsInputPhotoFileLocation(thumbType),
			ETag:          fmt.Sprintf(`"tg-%d-%d-%d"`, msg.ID, photo.ID, size),
		}, nil

	default:
		return nil, ErrUnsupportedMedia
	}
}

// FetchThumbnailBytes downloads the thumbnail (or photo image) for msgID in LOG_CHANNEL into JPEG bytes.
func (r *MediaResolver) FetchThumbnailBytes(ctx context.Context, msgID int) ([]byte, error) {
	return r.FetchThumbnailBytesInChannel(ctx, 0, msgID)
}

// FetchThumbnailBytesInChannel downloads the thumbnail (or photo image) for (channelID, msgID) into JPEG bytes.
func (r *MediaResolver) FetchThumbnailBytesInChannel(ctx context.Context, channelID int64, msgID int) ([]byte, error) {
	meta, err := r.GetInChannel(ctx, channelID, msgID)
	if err != nil {
		return nil, err
	}
	if meta.ThumbLocation == nil {
		if len(meta.InlineThumb) > 0 {
			return meta.InlineThumb, nil
		}
		return nil, ErrUnsupportedMedia
	}
	worker := r.pool.Primary()
	if worker == nil || !worker.IsHealthy(time.Now()) {
		w, aErr := r.pool.AcquireWorker(nil)
		if aErr != nil {
			if len(meta.InlineThumb) > 0 {
				return meta.InlineThumb, nil
			}
			return nil, aErr
		}
		worker = w
	}
	invoker, err := worker.FileInvoker(ctx, meta.DCID)
	if err != nil {
		return nil, err
	}

	const maxThumbBytes = 4 * 1024 * 1024
	const partLimit = 512 * 1024
	var buf []byte
	for offset := int64(0); offset < maxThumbBytes; {
		res, fErr := tg.NewClient(invoker).UploadGetFile(ctx, &tg.UploadGetFileRequest{
			Location: meta.ThumbLocation,
			Offset:   offset,
			Limit:    partLimit,
		})
		if fErr != nil {
			if len(meta.InlineThumb) > 0 && len(buf) == 0 {
				return meta.InlineThumb, nil
			}
			return nil, fErr
		}
		fileRes, ok := res.(*tg.UploadFile)
		if !ok || len(fileRes.Bytes) == 0 {
			break
		}
		buf = append(buf, fileRes.Bytes...)
		if len(fileRes.Bytes) < partLimit {
			break
		}
		offset += int64(len(fileRes.Bytes))
	}
	if len(buf) == 0 && len(meta.InlineThumb) > 0 {
		return meta.InlineThumb, nil
	}
	if len(buf) == 0 {
		return nil, ErrUnsupportedMedia
	}
	return buf, nil
}

func extractDocumentThumb(doc *tg.Document) (tg.InputFileLocationClass, []byte) {
	if doc == nil {
		return nil, nil
	}
	thumbType, size := bestPhotoSize(doc.Thumbs)
	var loc tg.InputFileLocationClass
	if thumbType != "" && size > 0 {
		loc = doc.AsInputDocumentFileLocation(thumbType)
	}
	var cached []byte
	var stripped []byte
	for _, s := range doc.Thumbs {
		switch p := s.(type) {
		case *tg.PhotoCachedSize:
			if len(p.Bytes) > len(cached) {
				cached = p.Bytes
			}
		case *tg.PhotoStrippedSize:
			if len(p.Bytes) >= 3 && p.Bytes[0] == 0x01 {
				stripped = decodeStrippedJPEG(p.Bytes)
			}
		}
	}
	if len(cached) > 0 {
		return loc, cached
	}
	return loc, stripped
}

// decodeStrippedJPEG reconstructs a valid JPEG thumbnail from Telegram's 3-byte photoStrippedSize header.
func decodeStrippedJPEG(raw []byte) []byte {
	if len(raw) < 4 || raw[0] != 0x01 {
		return nil
	}
	// Telegram stripped JPEG template per https://core.telegram.org/api/files#stripped-thumbnails
	header := []byte{
		0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46, 0x49, 0x46, 0x00, 0x01, 0x01, 0x00, 0x00, 0x01,
		0x00, 0x01, 0x00, 0x00, 0xff, 0xdb, 0x00, 0x43, 0x00, 0x28, 0x1c, 0x1e, 0x23, 0x1e, 0x19, 0x28,
		0x23, 0x21, 0x23, 0x2d, 0x2b, 0x28, 0x30, 0x3c, 0x64, 0x41, 0x3c, 0x37, 0x37, 0x3c, 0x7b, 0x58,
		0x5d, 0x49, 0x64, 0x91, 0x80, 0x99, 0x96, 0x8f, 0x80, 0x8c, 0x8a, 0xa0, 0xb4, 0xe6, 0xc3, 0xa0,
		0xaa, 0xda, 0xad, 0x8a, 0x8c, 0xc8, 0xff, 0xcb, 0xda, 0xee, 0xf5, 0xff, 0xff, 0xff, 0x9b, 0xc1,
		0xff, 0xff, 0xff, 0xfa, 0xff, 0xe6, 0xfd, 0xff, 0xf8, 0xff, 0xdb, 0x00, 0x43, 0x01, 0x2b, 0x2d,
		0x2d, 0x3c, 0x35, 0x3c, 0x76, 0x41, 0x41, 0x76, 0xf8, 0xa5, 0x8c, 0xa5, 0xf8, 0xf8, 0xf8, 0xf8,
		0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8,
		0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8,
		0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xf8, 0xff, 0xc0,
		0x00, 0x11, 0x08, 0x00, 0x00, 0x00, 0x00, 0x03, 0x01, 0x22, 0x00, 0x02, 0x11, 0x01, 0x03, 0x11,
		0x01, 0xff, 0xc4, 0x00, 0x1f, 0x00, 0x00, 0x01, 0x05, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09,
		0x0a, 0x0b, 0xff, 0xc4, 0x00, 0xb5, 0x10, 0x00, 0x02, 0x01, 0x03, 0x03, 0x02, 0x04, 0x03, 0x05,
		0x05, 0x04, 0x04, 0x00, 0x00, 0x01, 0x7d, 0x01, 0x02, 0x03, 0x00, 0x04, 0x11, 0x05, 0x12, 0x21,
		0x31, 0x41, 0x06, 0x13, 0x51, 0x61, 0x07, 0x22, 0x71, 0x14, 0x32, 0x81, 0x91, 0xa1, 0x08, 0x23,
		0x42, 0xb1, 0xc1, 0x15, 0x52, 0xd1, 0xf0, 0x24, 0x33, 0x62, 0x72, 0x82, 0x09, 0x0a, 0x16, 0x17,
		0x18, 0x19, 0x1a, 0x25, 0x26, 0x27, 0x28, 0x29, 0x2a, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39, 0x3a,
		0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49, 0x4a, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59, 0x5a,
		0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69, 0x6a, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7a,
		0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89, 0x8a, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99,
		0x9a, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7, 0xa8, 0xa9, 0xaa, 0xb2, 0xb3, 0xb4, 0xb5, 0xb6, 0xb7,
		0xb8, 0xb9, 0xba, 0xc2, 0xc3, 0xc4, 0xc5, 0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xd2, 0xd3, 0xd4, 0xd5,
		0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xe1, 0xe2, 0xe3, 0xe4, 0xe5, 0xe6, 0xe7, 0xe8, 0xe9, 0xea, 0xf1,
		0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8, 0xf9, 0xfa, 0xff, 0xc4, 0x00, 0x1f, 0x01, 0x00, 0x03,
		0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01,
		0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0xff, 0xc4, 0x00, 0xb5, 0x11, 0x00,
		0x02, 0x01, 0x02, 0x04, 0x04, 0x03, 0x04, 0x07, 0x05, 0x04, 0x04, 0x00, 0x01, 0x02, 0x77, 0x00,
		0x01, 0x02, 0x03, 0x11, 0x04, 0x05, 0x21, 0x31, 0x06, 0x12, 0x41, 0x51, 0x07, 0x61, 0x71, 0x13,
		0x22, 0x32, 0x81, 0x08, 0x14, 0x42, 0x91, 0xa1, 0xb1, 0xc1, 0x09, 0x23, 0x33, 0x52, 0xf0, 0x15,
		0x62, 0x72, 0xd1, 0x0a, 0x16, 0x24, 0x34, 0xe1, 0x25, 0xf1, 0x17, 0x18, 0x19, 0x1a, 0x26, 0x27,
		0x28, 0x29, 0x2a, 0x35, 0x36, 0x37, 0x38, 0x39, 0x3a, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49,
		0x4a, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59, 0x5a, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69,
		0x6a, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7a, 0x82, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88,
		0x89, 0x8a, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6,
		0xa7, 0xa8, 0xa9, 0xaa, 0xb2, 0xb3, 0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xc2, 0xc3, 0xc4,
		0xc5, 0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xd2, 0xd3, 0xd4, 0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xe2,
		0xe3, 0xe4, 0xe5, 0xe6, 0xe7, 0xe8, 0xe9, 0xea, 0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8, 0xf9,
		0xfa, 0xff, 0xda, 0x00, 0x0c, 0x03, 0x01, 0x00, 0x02, 0x11, 0x03, 0x11, 0x00, 0x3f, 0x00,
	}
	header[164] = raw[1]
	header[166] = raw[2]
	out := make([]byte, 0, len(header)+len(raw)-3+2)
	out = append(out, header...)
	out = append(out, raw[3:]...)
	out = append(out, 0xff, 0xd9)
	return out
}

func extractDocumentInfo(msgID int, doc *tg.Document, mimeType string, media *tg.MessageMediaDocument) (name string, width, height, durationSec int) {
	var fileName string
	var audioTitle string
	var audioPerformer string
	isAnimated := false

	for _, attr := range doc.Attributes {
		switch a := attr.(type) {
		case *tg.DocumentAttributeFilename:
			if strings.TrimSpace(a.FileName) != "" {
				fileName = tgcrypto.SanitizeFilename(a.FileName)
			}
		case *tg.DocumentAttributeVideo:
			width = a.W
			height = a.H
			durationSec = int(a.Duration)
		case *tg.DocumentAttributeImageSize:
			if width == 0 {
				width = a.W
				height = a.H
			}
		case *tg.DocumentAttributeAudio:
			audioTitle = strings.TrimSpace(a.Title)
			audioPerformer = strings.TrimSpace(a.Performer)
			if durationSec == 0 {
				durationSec = a.Duration
			}
		case *tg.DocumentAttributeAnimated:
			isAnimated = true
		}
	}
	if fileName != "" {
		return fileName, width, height, durationSec
	}

	ext := extFromMime(mimeType)
	if media.Voice && ext == ".bin" {
		ext = ".ogg"
	} else if media.Video && ext == ".bin" {
		ext = ".mp4"
	} else if isAnimated && ext == ".bin" {
		ext = ".mp4"
	}

	if audioTitle != "" {
		base := audioTitle
		if audioPerformer != "" {
			base = audioPerformer + " - " + audioTitle
		}
		return tgcrypto.SanitizeFilename(base + ext), width, height, durationSec
	}

	prefix := "file"
	switch {
	case media.Voice:
		prefix = "voice"
	case media.Round:
		prefix = "video_note"
	case media.Video:
		prefix = "video"
	case isAnimated:
		prefix = "animation"
	case strings.HasPrefix(mimeType, "audio/"):
		prefix = "audio"
	}
	return fmt.Sprintf("%s_%d%s", prefix, msgID, ext), width, height, durationSec
}

func extFromMime(mimeType string) string {
	known := map[string]string{
		"video/mp4":                               ".mp4",
		"video/x-matroska":                        ".mkv",
		"video/webm":                              ".webm",
		"video/quicktime":                         ".mov",
		"audio/mpeg":                              ".mp3",
		"audio/ogg":                               ".ogg",
		"audio/flac":                              ".flac",
		"audio/mp4":                               ".m4a",
		"image/jpeg":                              ".jpg",
		"image/png":                               ".png",
		"image/webp":                              ".webp",
		"image/gif":                               ".gif",
		"application/pdf":                         ".pdf",
		"application/zip":                         ".zip",
		"application/x-rar":                       ".rar",
		"application/x-7z-compressed":             ".7z",
		"application/vnd.android.package-archive": ".apk",
	}
	if ext, ok := known[strings.ToLower(mimeType)]; ok {
		return ext
	}
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}

func bestPhotoSize(sizes []tg.PhotoSizeClass) (string, int64) {
	bestType := ""
	var bestSize int64

	for _, s := range sizes {
		switch p := s.(type) {
		case *tg.PhotoSize:
			if int64(p.Size) > bestSize {
				bestSize = int64(p.Size)
				bestType = p.Type
			}
		case *tg.PhotoSizeProgressive:
			if len(p.Sizes) > 0 {
				last := int64(p.Sizes[len(p.Sizes)-1])
				if last > bestSize {
					bestSize = last
					bestType = p.Type
				}
			}
		}
	}
	return bestType, bestSize
}

// ExtractForwardedMessage parses the resulting message ID (and optional *tg.Message)
// returned from messages.forwardMessages into LOG_CHANNEL.
func ExtractForwardedMessage(u tg.UpdatesClass, targetChannelID int64) (int, *tg.Message, error) {
	var updates []tg.UpdateClass
	switch v := u.(type) {
	case *tg.Updates:
		updates = v.Updates
	case *tg.UpdatesCombined:
		updates = v.Updates
	case *tg.UpdateShort:
		updates = []tg.UpdateClass{v.Update}
	default:
		return 0, nil, fmt.Errorf("unexpected updates type %T", u)
	}

	var fallbackID int
	for _, upd := range updates {
		switch x := upd.(type) {
		case *tg.UpdateNewChannelMessage:
			if msg, ok := x.Message.(*tg.Message); ok {
				if peerCh, ok := msg.PeerID.(*tg.PeerChannel); ok && peerCh.ChannelID == targetChannelID {
					return msg.ID, msg, nil
				}
				if fallbackID == 0 {
					fallbackID = msg.ID
				}
			}
		case *tg.UpdateMessageID:
			if fallbackID == 0 {
				fallbackID = x.ID
			}
		}
	}

	if fallbackID > 0 {
		return fallbackID, nil, nil
	}
	return 0, nil, errors.New("forwarded message ID not found in Telegram response")
}
