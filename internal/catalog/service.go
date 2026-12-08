package catalog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/tg"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"

	"tg-dirl/internal/config"
	"tg-dirl/internal/db"
	tginternal "tg-dirl/internal/tg"
)

// StoreBackend defines the PostgreSQL persistence operations used by catalog.Service.
type StoreBackend interface {
	FindCatalogDuplicateForUpload(ctx context.Context, tgDocID int64, keys []string, mediaType, normalizedName string, year, season, episode int, resolution string, incomingScore int, incomingSample bool, policy string) (*db.CatalogFile, error)
	UpsertCatalogEntry(ctx context.Context, title db.CatalogTitle, file db.CatalogFile, policy string) (db.UpsertCatalogResult, error)
	UpdateTitleArtworkFromAlbum(ctx context.Context, groupedID int64, photoMsgID int) error
	UpdateTitleArtworkFromAlbumInChannel(ctx context.Context, channelID int64, groupedID int64, photoMsgID int) error
	MarkCatalogFileDeleted(ctx context.Context, msgID int) error
	MarkCatalogFileDeletedInChannel(ctx context.Context, channelID int64, msgID int) error
	CatalogWatermarks(ctx context.Context) (catalogMax int, overallMax int, err error)
	ListIndexedMsgIDs(ctx context.Context, limit int) ([]int, error)
	GetThumbInfo(ctx context.Context, msgID int) (*db.ThumbLookup, error)
	GetThumbInfoInChannel(ctx context.Context, channelID int64, msgID int) (*db.ThumbLookup, error)
	GetCatalogHome(ctx context.Context, userKey string) (*db.CatalogHomeData, error)
	GetCatalogHomeScoped(ctx context.Context, userKey string, kidsOnly bool) (*db.CatalogHomeData, error)
	QueryCatalogTitles(ctx context.Context, q, mediaType, genre, userKey string, limit, offset int) ([]db.CatalogTitle, int, error)
	GetCatalogTitleDetail(ctx context.Context, titleID int64, userKey string) (*db.CatalogTitleDetail, error)
	UpsertWatchProgress(ctx context.Context, userKey string, titleID int64, msgID int, positionMs, durationMs int64) error
	UpsertCatalogEpisodes(ctx context.Context, eps []db.CatalogEpisode) error
	UpsertCatalogSubtitle(ctx context.Context, sub db.CatalogSubtitle) error
	ListSimilarTitles(ctx context.Context, excludeTitleID int64, genres string, recTMDBIDs []int64, userKey string, limit int) ([]db.CatalogTitle, error)
	UpsertCatalogSource(ctx context.Context, channelRef string, channelID int64, title string) (db.CatalogSource, error)
	ListCatalogSources(ctx context.Context) ([]db.CatalogSource, error)
	GetCatalogSource(ctx context.Context, sourceID int64) (*db.CatalogSource, error)
	UpdateCatalogSourceProgress(ctx context.Context, sourceID int64, maxMsgID, scanCursor int, indexedDelta int64, status, lastError string) error
	DeleteCatalogSource(ctx context.Context, sourceID int64) error
	ListTitlesNeedingTMDB(ctx context.Context, limit int) ([]db.CatalogTitle, error)
	ApplyTitleTMDBEnrichment(ctx context.Context, titleID int64, meta *db.CatalogTitle) (int64, error)
	CountPendingTMDBSync(ctx context.Context) (int64, error)
}

// TitleExtras bundles a title's DB detail with lazily cached TMDB cast, trailer URL, and recommendations.
type TitleExtras struct {
	Detail        *db.CatalogTitleDetail
	Cast          []TMDBCastMember
	TrailerURL    string
	SimilarTitles []db.CatalogTitle
}

// SyncSummary describes the outcome of a channel history backfill run.
type SyncSummary struct {
	Scanned    int `json:"scanned"`
	Indexed    int `json:"indexed"`
	Duplicates int `json:"duplicates"`
	Deleted    int `json:"deleted"`
	MaxMsgID   int `json:"max_msg_id"`
}

// Service automates LOG_CHANNEL indexing, 3-tier deduplication, TMDB metadata enrichment,
// and on-disk Telegram thumbnail caching.
type Service struct {
	cfg       *config.Config
	log       *zap.Logger
	db        StoreBackend
	pool      *tginternal.Pool
	resolver  *tginternal.MediaResolver
	tmdb      *TMDBClient
	thumbsDir string

	sf            singleflight.Group
	syncMu        sync.Mutex
	syncing       atomic.Bool
	bgMu          sync.Mutex
	bgCtx         context.Context
	bgCancel      context.CancelFunc
	sourceMu      sync.Mutex
	sourceCancels map[int64]context.CancelFunc
	activeSources sync.Map // channelID int64 -> bool
	tmdbWake      chan struct{}
	thumbPruneAt  atomic.Int64

	pubStatsMu      sync.Mutex
	pubStatsCache   db.CatalogPublicStats
	pubStatsExp     time.Time
	pubUpdatesMu    sync.Mutex
	pubUpdatesCache []db.CatalogPublicUpdate
	pubUpdatesExp   time.Time
}

// NewService constructs a catalog Service wired to PostgreSQL, Telegram Pool, and disk thumbnail cache.
func NewService(
	cfg *config.Config,
	log *zap.Logger,
	database StoreBackend,
	pool *tginternal.Pool,
	resolver *tginternal.MediaResolver,
) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	thumbsDir := ""
	if cfg != nil && cfg.DataDir != "" {
		thumbsDir = filepath.Join(cfg.DataDir, "thumbs")
		_ = os.MkdirAll(thumbsDir, 0o700)
	}
	return &Service{
		cfg:           cfg,
		log:           log.Named("catalog"),
		db:            database,
		pool:          pool,
		resolver:      resolver,
		tmdb:          NewTMDBClient(""),
		thumbsDir:     thumbsDir,
		sourceCancels: make(map[int64]context.CancelFunc),
		tmdbWake:      make(chan struct{}, 1),
	}
}

// SetTMDBBaseURL overrides TMDB endpoint URL (useful for unit tests).
func (s *Service) SetTMDBBaseURL(u string) {
	if s != nil {
		s.tmdb = NewTMDBClient(u)
	}
}

// AttachDispatcher registers UpdateNewChannelMessage and UpdateDeleteChannelMessages listeners
// so media posted directly in LOG_CHANNEL is indexed automatically in real time.
func (s *Service) AttachDispatcher(dispatcher tg.UpdateDispatcher) {
	if s == nil {
		return
	}
	dispatcher.OnNewChannelMessage(func(ctx context.Context, _ tg.Entities, u *tg.UpdateNewChannelMessage) error {
		msg, ok := u.Message.(*tg.Message)
		if !ok || msg == nil || msg.Media == nil {
			return nil
		}
		chID, mine := s.classifyChannelPeer(msg.PeerID)
		if !mine {
			return nil
		}
		// Index asynchronously so Telegram update pipeline stays non-blocking.
		mCopy := msg
		go func() {
			iCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, err := s.IndexChannelMessageInChannel(iCtx, chID, mCopy, false); err != nil {
				s.log.Debug("Auto-index channel message skipped/failed", zap.Int64("channel_id", chID), zap.Int("msg_id", mCopy.ID), zap.Error(err))
			}
		}()
		return nil
	})
	dispatcher.OnDeleteChannelMessages(func(ctx context.Context, _ tg.Entities, u *tg.UpdateDeleteChannelMessages) error {
		if s.db == nil || s.pool == nil || u == nil {
			return nil
		}
		chID, mine := s.classifyRawChannelID(u.ChannelID)
		if !mine {
			return nil
		}
		ids := append([]int(nil), u.Messages...)
		go func() {
			dCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			for _, id := range ids {
				_ = s.db.MarkCatalogFileDeletedInChannel(dCtx, chID, id)
				s.removeCachedThumbInChannel(chID, id)
			}
		}()
		return nil
	})
}

func (s *Service) classifyChannelPeer(peer tg.PeerClass) (int64, bool) {
	if peer == nil {
		return 0, false
	}
	pCh, ok := peer.(*tg.PeerChannel)
	if !ok {
		return 0, false
	}
	return s.classifyRawChannelID(pCh.ChannelID)
}

func (s *Service) classifyRawChannelID(rawChannelID int64) (int64, bool) {
	if rawChannelID <= 0 {
		return 0, false
	}
	if s.pool != nil {
		if logCh, err := s.pool.LogInputChannel(); err == nil && logCh != nil && logCh.ChannelID == rawChannelID {
			return 0, true
		}
	}
	if _, ok := s.activeSources.Load(rawChannelID); ok {
		return rawChannelID, true
	}
	return 0, false
}

// FindExistingForUpload runs the pre-forward 3-tier dedup check before forwarding a user's file to LOG_CHANNEL.
// Returns (existingMsgID, existingMeta, true) when the file (or an equal/better copy in keep_best mode)
// is already live in LOG_CHANNEL so forwarding can be skipped safely.
func (s *Service) FindExistingForUpload(ctx context.Context, meta *tginternal.FileMeta) (int, *tginternal.FileMeta, bool) {
	if s == nil || s.db == nil || meta == nil {
		return 0, nil, false
	}
	if !IsVideoMedia(meta.MimeType, meta.FileName) {
		return 0, nil, false
	}

	parsed := ParseMedia(meta.FileName, meta.Caption, meta.Width, meta.Height, meta.DurationSec)
	if meta.Size > 0 && meta.Size < minPlayableVideoBytes {
		parsed.IsSample = true
	}
	keys := []string{parsed.FallbackKey}
	if tmMeta, _ := s.tmdb.Search(ctx, s.tmdbKey(), parsed); tmMeta != nil && tmMeta.TMDBID > 0 {
		keys = append(keys, fmt.Sprintf("tmdb:%s:%d", parsed.MediaType, tmMeta.TMDBID))
	}

	dup, err := s.db.FindCatalogDuplicateForUpload(
		ctx,
		meta.DocID,
		keys,
		parsed.MediaType,
		parsed.NormalizedName,
		parsed.Year,
		parsed.Season,
		parsed.Episode,
		parsed.Resolution,
		parsed.QualityScore,
		parsed.IsSample,
		s.policy(),
	)
	if err != nil || dup == nil || dup.MsgID <= 0 {
		return 0, nil, false
	}

	// Verify the candidate message still exists in LOG_CHANNEL before skipping forward.
	if s.resolver != nil {
		liveMeta, rErr := s.resolver.Get(ctx, dup.MsgID)
		if rErr != nil {
			if errors.Is(rErr, tginternal.ErrMessageNotFound) || errors.Is(rErr, tginternal.ErrUnsupportedMedia) {
				_ = s.db.MarkCatalogFileDeleted(ctx, dup.MsgID)
				s.removeCachedThumb(dup.MsgID)
			}
			return 0, nil, false
		}
		return dup.MsgID, liveMeta, true
	}
	return dup.MsgID, nil, true
}

// IndexChannelMessage parses, enriches, deduplicates, caches artwork for, and stores a LOG_CHANNEL message.
func (s *Service) IndexChannelMessage(ctx context.Context, msg *tg.Message) (*db.UpsertCatalogResult, error) {
	return s.IndexChannelMessageInChannel(ctx, 0, msg, false)
}

const minPlayableVideoBytes int64 = 2 * 1024 * 1024 // Ignore corrupt < 2 MiB stubs when selecting best playable edition

// IndexChannelMessageInChannel parses and stores a message from channelID (0 = primary LOG_CHANNEL).
// When fastBulk is true (Stage-1 550k+ backfill), synchronous TMDB calls and eager thumb downloads are
// skipped so batched indexing runs at maximum Telegram rate; Stage-2 TMDB enrichment handles them asynchronously.
func (s *Service) IndexChannelMessageInChannel(ctx context.Context, channelID int64, msg *tg.Message, fastBulk bool) (*db.UpsertCatalogResult, error) {
	if s == nil || s.db == nil || msg == nil || msg.Media == nil || msg.ID <= 0 {
		return nil, nil
	}

	meta, err := tginternal.ExtractFileMeta(msg)
	if err != nil {
		if errors.Is(err, tginternal.ErrUnsupportedMedia) {
			return nil, nil
		}
		return nil, err
	}
	meta.ChannelID = channelID

	// Album photos (image/jpeg in same GroupedID) become poster artwork, and .srt/.vtt/.ass sidecars are indexed as subtitles.
	if !IsVideoMedia(meta.MimeType, meta.FileName) {
		if strings.HasPrefix(strings.ToLower(meta.MimeType), "image/") && meta.GroupedID != 0 {
			_ = s.db.UpdateTitleArtworkFromAlbumInChannel(ctx, channelID, meta.GroupedID, msg.ID)
			if !fastBulk {
				_, _ = s.EnsureThumbnailCachedInChannel(ctx, channelID, msg.ID, meta)
			}
		} else if IsSubtitleMedia(meta.FileName) {
			lang, season, ep, norm := ExtractSubtitleMeta(meta.FileName)
			_ = s.db.UpsertCatalogSubtitle(ctx, db.CatalogSubtitle{
				ChannelID:      channelID,
				MsgID:          msg.ID,
				TGDocID:        meta.DocID,
				NormalizedName: norm,
				Language:       lang,
				FileName:       meta.FileName,
				Season:         season,
				Episode:        ep,
				GroupedID:      meta.GroupedID,
			})
		}
		return nil, nil
	}

	if s.resolver != nil && !fastBulk {
		s.resolver.Prime(meta)
	}

	parsed := ParseMedia(meta.FileName, meta.Caption, meta.Width, meta.Height, meta.DurationSec)
	if meta.Size > 0 && meta.Size < minPlayableVideoBytes {
		parsed.IsSample = true
	}
	title := db.CatalogTitle{
		CanonicalKey:   parsed.CanonicalKey,
		MediaType:      parsed.MediaType,
		Title:          parsed.Title,
		NormalizedName: parsed.NormalizedName,
		Year:           parsed.Year,
		RuntimeSec:     meta.DurationSec,
	}

	if !fastBulk {
		if tmMeta, tErr := s.tmdb.Search(ctx, s.tmdbKey(), parsed); tErr == nil && tmMeta != nil && tmMeta.TMDBID > 0 {
			applyTMDBMetadataToTitle(&title, parsed.MediaType, tmMeta)
		}
	}

	hasThumb := meta.ThumbLocation != nil || len(meta.InlineThumb) > 0
	if hasThumb && !parsed.IsSample && !fastBulk {
		_, _ = s.EnsureThumbnailCachedInChannel(ctx, channelID, msg.ID, meta)
	}

	createdAt := meta.ModTime
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}

	file := db.CatalogFile{
		ChannelID:    channelID,
		MsgID:        msg.ID,
		TGDocID:      meta.DocID,
		FileName:     meta.FileName,
		Size:         meta.Size,
		MimeType:     meta.MimeType,
		DurationSec:  meta.DurationSec,
		Width:        meta.Width,
		Height:       meta.Height,
		Resolution:   parsed.Resolution,
		QualityLabel: parsed.QualityLabel,
		QualityScore: parsed.QualityScore,
		IsSample:     parsed.IsSample,
		Season:       parsed.Season,
		Episode:      parsed.Episode,
		GroupedID:    meta.GroupedID,
		HasTGThumb:   hasThumb,
		CreatedAt:    createdAt,
	}

	res, err := s.db.UpsertCatalogEntry(ctx, title, file, s.policy())
	if err != nil {
		return nil, err
	}

	if s.autoDelete() && channelID == 0 {
		if res.HiddenNew {
			s.deleteChannelMessages(ctx, []int{msg.ID})
		} else if len(res.HiddenMsgIDs) > 0 {
			s.deleteChannelMessages(ctx, res.HiddenMsgIDs)
		}
	}
	if fastBulk && res.Inserted {
		s.TriggerTMDBEnricher()
	}

	return &res, nil
}

// EnsureThumbnailCached returns cached JPEG bytes for LOG_CHANNEL msgID, downloading from Telegram if missing.
func (s *Service) EnsureThumbnailCached(ctx context.Context, msgID int, preloadedMeta *tginternal.FileMeta) ([]byte, error) {
	return s.EnsureThumbnailCachedInChannel(ctx, 0, msgID, preloadedMeta)
}

// EnsureThumbnailCachedInChannel returns cached JPEG bytes for (channelID, msgID), downloading lazily on demand.
func (s *Service) EnsureThumbnailCachedInChannel(ctx context.Context, channelID int64, msgID int, preloadedMeta *tginternal.FileMeta) ([]byte, error) {
	if s == nil || msgID <= 0 {
		return nil, tginternal.ErrMessageNotFound
	}
	if data := s.readCachedThumbInChannel(channelID, msgID); len(data) > 0 {
		return data, nil
	}

	val, err, _ := s.sf.Do(fmt.Sprintf("thumb:%d:%d", channelID, msgID), func() (any, error) {
		if data := s.readCachedThumbInChannel(channelID, msgID); len(data) > 0 {
			return data, nil
		}
		if preloadedMeta != nil && len(preloadedMeta.InlineThumb) > 0 && preloadedMeta.ThumbLocation == nil {
			s.writeCachedThumbInChannel(channelID, msgID, preloadedMeta.InlineThumb)
			return preloadedMeta.InlineThumb, nil
		}
		if s.resolver == nil {
			if preloadedMeta != nil && len(preloadedMeta.InlineThumb) > 0 {
				return preloadedMeta.InlineThumb, nil
			}
			return nil, tginternal.ErrUnsupportedMedia
		}
		bytesData, fetchErr := s.resolver.FetchThumbnailBytesInChannel(ctx, channelID, msgID)
		if fetchErr != nil {
			return nil, fetchErr
		}
		s.writeCachedThumbInChannel(channelID, msgID, bytesData)
		return bytesData, nil
	})
	if err != nil {
		return nil, err
	}
	return val.([]byte), nil
}

// GetThumbBytes resolves thumbnail bytes for primary LOG_CHANNEL msgID.
func (s *Service) GetThumbBytes(ctx context.Context, msgID int) (posterURL string, data []byte, err error) {
	return s.GetThumbBytesInChannel(ctx, 0, msgID)
}

// GetThumbBytesInChannel resolves thumbnail bytes across primary LOG_CHANNEL or archive channels.
func (s *Service) GetThumbBytesInChannel(ctx context.Context, channelID int64, msgID int) (posterURL string, data []byte, err error) {
	if s == nil || msgID <= 0 {
		return "", nil, tginternal.ErrMessageNotFound
	}
	if b := s.readCachedThumbInChannel(channelID, msgID); len(b) > 0 {
		return "", b, nil
	}

	targetChID := channelID
	targetID := msgID
	if s.db != nil {
		if info, iErr := s.db.GetThumbInfoInChannel(ctx, channelID, msgID); iErr == nil && info != nil {
			if info.ThumbMsgID > 0 {
				targetChID = info.ThumbChannelID
				targetID = info.ThumbMsgID
			} else if info.ChannelID != 0 {
				targetChID = info.ChannelID
			}
			posterURL = info.PosterURL
		}
	}

	b, err := s.EnsureThumbnailCachedInChannel(ctx, targetChID, targetID, nil)
	if err == nil && len(b) > 0 {
		return posterURL, b, nil
	}
	if targetID != msgID || targetChID != channelID {
		if b2, err2 := s.EnsureThumbnailCachedInChannel(ctx, channelID, msgID, nil); err2 == nil && len(b2) > 0 {
			return posterURL, b2, nil
		}
	}
	return posterURL, nil, err
}

// SyncChannelHistory backfills existing messages from LOG_CHANNEL using batched channels.getMessages
// (bot accounts cannot call messages.getHistory) and removes deleted channel entries.
func (s *Service) SyncChannelHistory(ctx context.Context, fullRescan bool) (SyncSummary, error) {
	var summary SyncSummary
	if s == nil || s.db == nil || s.pool == nil {
		return summary, errors.New("catalog service or pool unavailable")
	}
	if !s.syncMu.TryLock() {
		return summary, errors.New("sync already in progress")
	}
	defer s.syncMu.Unlock()
	s.syncing.Store(true)
	defer s.syncing.Store(false)

	primary := s.pool.Primary()
	if primary == nil {
		return summary, errors.New("primary bot not ready")
	}
	ch, err := s.pool.LogInputChannel()
	if err != nil {
		return summary, err
	}

	// 1. Verify existing indexed messages are still live in LOG_CHANNEL (prune deleted posts).
	if existingIDs, lErr := s.db.ListIndexedMsgIDs(ctx, 2000); lErr == nil && len(existingIDs) > 0 {
		const batchSize = 100
		for i := 0; i < len(existingIDs); i += batchSize {
			if ctx.Err() != nil {
				return summary, ctx.Err()
			}
			end := min(i+batchSize, len(existingIDs))
			chunk := existingIDs[i:end]
			found, fetchErr := s.fetchChannelMessages(ctx, primary.API, ch, chunk)
			if fetchErr != nil {
				continue
			}
			for _, id := range chunk {
				m, exists := found[id]
				if !exists || m == nil || m.Media == nil {
					_ = s.db.MarkCatalogFileDeleted(ctx, id)
					s.removeCachedThumb(id)
					summary.Deleted++
				} else if fullRescan {
					if res, iErr := s.IndexChannelMessage(ctx, m); iErr == nil && res != nil {
						summary.Indexed++
					}
				}
			}
		}
	}

	// 2. Determine scan range: on first catalog build (catalogMax == 0) or fullRescan, scan from 1;
	// otherwise start incrementally from catalogMax - 25, scanning past known overallMax until 5 empty windows.
	catalogMax, knownMax, _ := s.db.CatalogWatermarks(ctx)
	startID := 1
	if !fullRescan && catalogMax > 25 {
		startID = catalogMax - 25
	}

	const window = 100
	const maxEmptyWindows = 5
	emptyStreak := 0
	cur := startID
	for emptyStreak < maxEmptyWindows {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		batch := make([]int, window)
		for i := 0; i < window; i++ {
			batch[i] = cur + i
		}
		msgs, fetchErr := s.fetchChannelMessages(ctx, primary.API, ch, batch)
		if fetchErr != nil {
			return summary, fetchErr
		}
		summary.Scanned += window

		foundAny := false
		for _, id := range batch {
			m := msgs[id]
			if m == nil {
				continue
			}
			foundAny = true
			if id > summary.MaxMsgID {
				summary.MaxMsgID = id
			}
			if m.Media == nil {
				continue
			}
			res, iErr := s.IndexChannelMessage(ctx, m)
			if iErr != nil {
				s.log.Warn("Backfill message index failed", zap.Int("msg_id", id), zap.Error(iErr))
				continue
			}
			if res != nil {
				summary.Indexed++
				if res.HiddenNew || res.ReplacedExisting {
					summary.Duplicates++
				}
			}
		}
		if foundAny || cur+window <= knownMax {
			emptyStreak = 0
		} else {
			emptyStreak++
		}
		cur += window
	}

	if summary.MaxMsgID == 0 {
		summary.MaxMsgID = knownMax
	}
	return summary, nil
}

// Passthrough read/update methods for HTTP API server.
func (s *Service) Home(ctx context.Context, userKey string) (*db.CatalogHomeData, error) {
	return s.HomeScoped(ctx, userKey, false)
}

func (s *Service) HomeScoped(ctx context.Context, userKey string, kidsOnly bool) (*db.CatalogHomeData, error) {
	if s == nil || s.db == nil {
		return &db.CatalogHomeData{
			ContinueWatching: []db.CatalogTitle{},
			MyList:           []db.CatalogTitle{},
			RecentlyAdded:    []db.CatalogTitle{},
			Movies:           []db.CatalogTitle{},
			Series:           []db.CatalogTitle{},
			Genres:           []string{},
		}, nil
	}
	return s.db.GetCatalogHomeScoped(ctx, userKey, kidsOnly)
}

func (s *Service) Search(ctx context.Context, q, mediaType, genre, userKey string, limit, offset int) ([]db.CatalogTitle, int, error) {
	if s == nil || s.db == nil {
		return []db.CatalogTitle{}, 0, nil
	}
	return s.db.QueryCatalogTitles(ctx, q, mediaType, genre, userKey, limit, offset)
}

func (s *Service) Detail(ctx context.Context, titleID int64, userKey string) (*db.CatalogTitleDetail, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	return s.db.GetCatalogTitleDetail(ctx, titleID, userKey)
}

// DetailWithExtras returns Detail enriched lazily with TMDB cast, trailer URL, TV season episodes, and similar titles.
func (s *Service) DetailWithExtras(ctx context.Context, titleID int64, userKey string) (*TitleExtras, error) {
	detail, err := s.Detail(ctx, titleID, userKey)
	if err != nil || detail == nil {
		return nil, err
	}

	tmdbKey := s.tmdbKey()
	// Lazy on-demand Stage-2 enrichment when a Stage-1 archive title is opened before background TMDB sync reaches it.
	if detail.Title.TMDBID == 0 && detail.Title.NeedsTMDBSync && tmdbKey != "" {
		enCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		targetID := s.enrichTitleSync(enCtx, detail.Title)
		cancel()
		if targetID > 0 {
			if refreshed, rErr := s.Detail(ctx, targetID, userKey); rErr == nil && refreshed != nil {
				detail = refreshed
				titleID = targetID
			}
		}
	}

	out := &TitleExtras{
		Detail: detail,
	}
	if detail.Title.MediaType == "series" && detail.Title.TMDBID > 0 && tmdbKey != "" {
		existingSeasons := make(map[int]bool)
		for _, ep := range detail.Episodes {
			existingSeasons[ep.Season] = true
		}
		neededSeasons := make(map[int]bool)
		for _, f := range detail.Files {
			if f.Season > 0 && !existingSeasons[f.Season] {
				neededSeasons[f.Season] = true
			}
		}
		if len(neededSeasons) > 0 {
			epCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			var toSave []db.CatalogEpisode
			for seasonNum := range neededSeasons {
				if fetched, sErr := s.tmdb.FetchSeasonDetails(epCtx, tmdbKey, detail.Title.TMDBID, seasonNum); sErr == nil {
					for _, tmEp := range fetched {
						dbEp := db.CatalogEpisode{
							TitleID:    titleID,
							Season:     tmEp.Season,
							Episode:    tmEp.Episode,
							Name:       tmEp.Name,
							Overview:   tmEp.Overview,
							AirDate:    tmEp.AirDate,
							StillURL:   tmEp.StillURL,
							RuntimeSec: tmEp.RuntimeSec,
						}
						toSave = append(toSave, dbEp)
						detail.Episodes = append(detail.Episodes, dbEp)
					}
				}
			}
			cancel()
			if len(toSave) > 0 {
				_ = s.db.UpsertCatalogEpisodes(ctx, toSave)
			}
		}
	}

	var recIDs []int64
	if detail.Title.TMDBID > 0 && tmdbKey != "" {
		exCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		if extras, xErr := s.tmdb.FetchExtras(exCtx, tmdbKey, detail.Title.MediaType, detail.Title.TMDBID); xErr == nil && extras != nil {
			out.Cast = extras.Cast
			out.TrailerURL = extras.TrailerURL
			recIDs = extras.RecommendationIDs
		}
		cancel()
	}

	if s.db != nil {
		if similar, simErr := s.db.ListSimilarTitles(ctx, titleID, detail.Title.Genres, recIDs, userKey, 10); simErr == nil {
			out.SimilarTitles = similar
		}
	}
	return out, nil
}

func (s *Service) SaveProgress(ctx context.Context, userKey string, titleID int64, msgID int, positionMs, durationMs int64) error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.UpsertWatchProgress(ctx, userKey, titleID, msgID, positionMs, durationMs)
}

func (s *Service) fetchChannelMessages(ctx context.Context, api *tg.Client, ch *tg.InputChannel, ids []int) (map[int]*tg.Message, error) {
	reqIDs := make([]tg.InputMessageClass, len(ids))
	for i, id := range ids {
		reqIDs[i] = &tg.InputMessageID{ID: id}
	}
	res, err := api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
		Channel: ch,
		ID:      reqIDs,
	})
	if err != nil {
		return nil, err
	}
	out := make(map[int]*tg.Message, len(ids))
	var list []tg.MessageClass
	switch v := res.(type) {
	case *tg.MessagesMessages:
		list = v.Messages
	case *tg.MessagesMessagesSlice:
		list = v.Messages
	case *tg.MessagesChannelMessages:
		list = v.Messages
	}
	for _, mc := range list {
		if m, ok := mc.(*tg.Message); ok && m != nil {
			out[m.ID] = m
		}
	}
	return out, nil
}

func (s *Service) deleteChannelMessages(ctx context.Context, msgIDs []int) {
	if s.pool == nil || len(msgIDs) == 0 {
		return
	}
	primary := s.pool.Primary()
	if primary == nil {
		return
	}
	ch, err := s.pool.LogInputChannel()
	if err != nil {
		return
	}
	if _, dErr := primary.API.ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{
		Channel: ch,
		ID:      msgIDs,
	}); dErr != nil {
		s.log.Warn("Auto-delete duplicate channel message failed", zap.Ints("msg_ids", msgIDs), zap.Error(dErr))
	}
}

func (s *Service) thumbPathInChannel(channelID int64, msgID int) string {
	if s.thumbsDir == "" || msgID <= 0 {
		return ""
	}
	if channelID > 0 {
		return filepath.Join(s.thumbsDir, fmt.Sprintf("c%d_%d.jpg", channelID, msgID))
	}
	return filepath.Join(s.thumbsDir, fmt.Sprintf("%d.jpg", msgID))
}

func (s *Service) readCachedThumbInChannel(channelID int64, msgID int) []byte {
	p := s.thumbPathInChannel(channelID, msgID)
	if p == "" {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil || len(b) == 0 {
		return nil
	}
	return b
}

func (s *Service) writeCachedThumbInChannel(channelID int64, msgID int, data []byte) {
	p := s.thumbPathInChannel(channelID, msgID)
	if p == "" || len(data) == 0 {
		return
	}
	_ = os.MkdirAll(s.thumbsDir, 0o700)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		_ = os.Rename(tmp, p)
	}
	s.pruneThumbCacheIfNeeded()
}

func (s *Service) removeCachedThumb(msgID int) {
	s.removeCachedThumbInChannel(0, msgID)
}

func (s *Service) removeCachedThumbInChannel(channelID int64, msgID int) {
	p := s.thumbPathInChannel(channelID, msgID)
	if p != "" {
		_ = os.Remove(p)
	}
}

func (s *Service) pruneThumbCacheIfNeeded() {
	if s.thumbsDir == "" {
		return
	}
	now := time.Now().Unix()
	last := s.thumbPruneAt.Load()
	if now-last < 60 || !s.thumbPruneAt.CompareAndSwap(last, now) {
		return
	}
	go func() {
		const maxThumbDirBytes = 350 * 1024 * 1024 // 350 MB cap for Oracle Free VPS disk health
		entries, err := os.ReadDir(s.thumbsDir)
		if err != nil || len(entries) == 0 {
			return
		}
		type thumbEntry struct {
			name string
			size int64
			mod  int64
		}
		var list []thumbEntry
		var total int64
		for _, e := range entries {
			if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
				continue
			}
			info, iErr := e.Info()
			if iErr != nil {
				continue
			}
			sz := info.Size()
			total += sz
			list = append(list, thumbEntry{name: e.Name(), size: sz, mod: info.ModTime().UnixNano()})
		}
		if total <= maxThumbDirBytes {
			return
		}
		sort.Slice(list, func(i, j int) bool { return list[i].mod < list[j].mod })
		for _, item := range list {
			if total <= maxThumbDirBytes*85/100 {
				break
			}
			_ = os.Remove(filepath.Join(s.thumbsDir, item.name))
			total -= item.size
		}
	}()
}

func (s *Service) tmdbKey() string {
	if s.cfg == nil {
		return ""
	}
	return s.cfg.GetTMDBAPIKey()
}

func (s *Service) policy() string {
	if s.cfg == nil {
		return "keep_best"
	}
	return s.cfg.GetDuplicateEditionPolicy()
}

func (s *Service) autoDelete() bool {
	if s.cfg == nil {
		return false
	}
	return s.cfg.GetAutoDeleteDuplicates()
}

type publicStatsBackend interface {
	GetCatalogPublicStats(ctx context.Context) (db.CatalogPublicStats, error)
}

// PublicStats returns cached (60s TTL) aggregate catalog totals safe for unauthenticated landing pages.
func (s *Service) PublicStats(ctx context.Context) (db.CatalogPublicStats, error) {
	if s == nil {
		return db.CatalogPublicStats{}, nil
	}
	now := time.Now()
	s.pubStatsMu.Lock()
	if !s.pubStatsExp.IsZero() && now.Before(s.pubStatsExp) {
		cached := s.pubStatsCache
		s.pubStatsMu.Unlock()
		return cached, nil
	}
	s.pubStatsMu.Unlock()

	backend, ok := s.db.(publicStatsBackend)
	if !ok {
		return db.CatalogPublicStats{}, nil
	}
	stats, err := backend.GetCatalogPublicStats(ctx)
	if err != nil {
		return stats, err
	}
	s.pubStatsMu.Lock()
	s.pubStatsCache = stats
	s.pubStatsExp = time.Now().Add(60 * time.Second)
	s.pubStatsMu.Unlock()
	return stats, nil
}

type publicUpdatesBackend interface {
	GetCatalogRecentUpdates(ctx context.Context, limit int) ([]db.CatalogPublicUpdate, error)
}

// PublicUpdates returns cached (30s TTL) recently indexed title updates for the homepage showcase.
func (s *Service) PublicUpdates(ctx context.Context, limit int) ([]db.CatalogPublicUpdate, error) {
	if s == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 24 {
		limit = 12
	}
	now := time.Now()
	s.pubUpdatesMu.Lock()
	if !s.pubUpdatesExp.IsZero() && now.Before(s.pubUpdatesExp) && len(s.pubUpdatesCache) > 0 {
		out := make([]db.CatalogPublicUpdate, min(limit, len(s.pubUpdatesCache)))
		copy(out, s.pubUpdatesCache[:len(out)])
		s.pubUpdatesMu.Unlock()
		return out, nil
	}
	s.pubUpdatesMu.Unlock()

	backend, ok := s.db.(publicUpdatesBackend)
	if !ok {
		return nil, nil
	}
	updates, err := backend.GetCatalogRecentUpdates(ctx, limit)
	if err != nil {
		return updates, err
	}
	s.pubUpdatesMu.Lock()
	s.pubUpdatesCache = updates
	s.pubUpdatesExp = time.Now().Add(30 * time.Second)
	s.pubUpdatesMu.Unlock()
	return updates, nil
}
