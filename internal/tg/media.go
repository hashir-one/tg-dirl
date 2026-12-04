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

const metaCacheTTL = 15 * time.Minute

// FileMeta describes a downloadable Telegram file stored in LOG_CHANNEL.
type FileMeta struct {
	MsgID    int
	FileName string
	Size     int64
	MimeType string
	DCID     int
	ModTime  time.Time
	Location tg.InputFileLocationClass
	ETag     string
}

type metaCacheKey struct {
	MsgID    int
	WorkerID string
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
	cache, _ := lru.New[metaCacheKey, cachedMeta](4096)
	return &MediaResolver{
		pool:  pool,
		cache: cache,
	}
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
	r.cache.Add(metaCacheKey{MsgID: meta.MsgID, WorkerID: workerID}, cachedMeta{
		meta:      meta,
		expiresAt: time.Now().Add(metaCacheTTL),
	})
	r.mu.Unlock()
}

// Invalidate removes msgID from workerID's cache (or primary if empty).
func (r *MediaResolver) Invalidate(msgID int, workerID string) {
	if r == nil || r.cache == nil {
		return
	}
	if workerID == "" && r.pool != nil && r.pool.Primary() != nil {
		workerID = r.pool.Primary().ID
	}
	r.mu.Lock()
	r.cache.Remove(metaCacheKey{MsgID: msgID, WorkerID: workerID})
	r.mu.Unlock()
}

// Get returns FileMeta for HTTP headers / routing using any available healthy worker,
// checking all cached candidates before issuing RPCs and falling back across bot/user workers
// if the primary bot cannot read another bot's message (e.g. inside a Telegram supergroup).
func (r *MediaResolver) Get(ctx context.Context, msgID int) (*FileMeta, error) {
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
		key := metaCacheKey{MsgID: msgID, WorkerID: w.ID}
		if entry, ok := r.cache.Get(key); ok && now.Before(entry.expiresAt) {
			r.mu.Unlock()
			return entry.meta, nil
		}
	}
	r.mu.Unlock()

	var lastErr error
	for _, w := range candidates {
		meta, err := r.GetForWorker(ctx, msgID, w)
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

// GetForWorker returns cached FileMeta scoped to worker or queries LOG_CHANNEL via that worker.
func (r *MediaResolver) GetForWorker(ctx context.Context, msgID int, worker *Worker) (*FileMeta, error) {
	if msgID <= 0 {
		return nil, ErrMessageNotFound
	}
	if worker == nil {
		return nil, errors.New("worker is nil")
	}

	key := metaCacheKey{MsgID: msgID, WorkerID: worker.ID}
	r.mu.Lock()
	if entry, ok := r.cache.Get(key); ok && time.Now().Before(entry.expiresAt) {
		r.mu.Unlock()
		return entry.meta, nil
	}
	r.mu.Unlock()

	return r.fetchForWorker(ctx, msgID, worker)
}

// RefreshForWorker invalidates worker's cached FileMeta and fetches a fresh FileReference from Telegram.
func (r *MediaResolver) RefreshForWorker(ctx context.Context, msgID int, worker *Worker) (*FileMeta, error) {
	if worker == nil {
		return nil, errors.New("worker is nil")
	}
	r.Invalidate(msgID, worker.ID)
	return r.fetchForWorker(ctx, msgID, worker)
}

func (r *MediaResolver) fetchForWorker(ctx context.Context, msgID int, worker *Worker) (*FileMeta, error) {
	sfKey := fmt.Sprintf("meta:%s:%d", worker.ID, msgID)
	v, err, _ := r.sf.Do(sfKey, func() (any, error) {
		cacheKey := metaCacheKey{MsgID: msgID, WorkerID: worker.ID}
		r.mu.Lock()
		if entry, ok := r.cache.Get(cacheKey); ok && time.Now().Before(entry.expiresAt) {
			r.mu.Unlock()
			return entry.meta, nil
		}
		r.mu.Unlock()

		ch, ok := worker.LogChannel()
		if !ok {
			return nil, fmt.Errorf("worker %s has no resolved LOG_CHANNEL", worker.ID)
		}

		res, err := worker.API.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
			Channel: ch,
			ID:      []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}},
		})
		if err != nil {
			return nil, fmt.Errorf("channels.getMessages(%d) on %s: %w", msgID, worker.ID, err)
		}

		msg, ok := extractMessageByID(res, msgID)
		if !ok {
			return nil, ErrMessageNotFound
		}

		meta, err := ExtractFileMeta(msg)
		if err != nil {
			return nil, err
		}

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
		if !ok {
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
		name := extractDocumentName(msg.ID, doc, mimeType, media)
		modTS := doc.Date
		if modTS <= 0 {
			modTS = msg.Date
		}
		modTime := time.Unix(int64(modTS), 0).UTC()
		if modTS <= 0 {
			modTime = time.Now().UTC()
		}
		return &FileMeta{
			MsgID:    msg.ID,
			FileName: name,
			Size:     doc.Size,
			MimeType: mimeType,
			DCID:     doc.DCID,
			ModTime:  modTime,
			Location: doc.AsInputDocumentFileLocation(""),
			ETag:     fmt.Sprintf(`"tg-%d-%d-%d"`, msg.ID, doc.ID, doc.Size),
		}, nil

	case *tg.MessageMediaPhoto:
		photoClass, ok := media.GetPhoto()
		if !ok {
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
			MsgID:    msg.ID,
			FileName: fmt.Sprintf("photo_%d.jpg", msg.ID),
			Size:     size,
			MimeType: "image/jpeg",
			DCID:     photo.DCID,
			ModTime:  modTime,
			Location: photo.AsInputPhotoFileLocation(thumbType),
			ETag:     fmt.Sprintf(`"tg-%d-%d-%d"`, msg.ID, photo.ID, size),
		}, nil

	default:
		return nil, ErrUnsupportedMedia
	}
}

func extractDocumentName(msgID int, doc *tg.Document, mimeType string, media *tg.MessageMediaDocument) string {
	var audioTitle string
	var audioPerformer string
	isAnimated := false

	for _, attr := range doc.Attributes {
		switch a := attr.(type) {
		case *tg.DocumentAttributeFilename:
			if strings.TrimSpace(a.FileName) != "" {
				return tgcrypto.SanitizeFilename(a.FileName)
			}
		case *tg.DocumentAttributeAudio:
			audioTitle = strings.TrimSpace(a.Title)
			audioPerformer = strings.TrimSpace(a.Performer)
		case *tg.DocumentAttributeAnimated:
			isAnimated = true
		}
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
		return tgcrypto.SanitizeFilename(base + ext)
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
	return fmt.Sprintf("%s_%d%s", prefix, msgID, ext)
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
