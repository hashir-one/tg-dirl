package catalog

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"go.uber.org/zap"

	"tg-dirl/internal/db"
)

// StartBackgroundWorkers launches the background TMDB enrichment loop and resumes any interrupted
// multi-channel archive backfills cleanly across server restarts.
func (s *Service) StartBackgroundWorkers(ctx context.Context) {
	if s == nil {
		return
	}
	s.bgMu.Lock()
	if s.bgCancel != nil {
		s.bgCancel()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	bgCtx, cancel := context.WithCancel(ctx)
	s.bgCtx = bgCtx
	s.bgCancel = cancel
	s.bgMu.Unlock()

	s.RefreshActiveSources(bgCtx)
	go s.runTMDBEnricherLoop(bgCtx)

	if s.db != nil {
		if sources, err := s.db.ListCatalogSources(bgCtx); err == nil {
			for _, src := range sources {
				if src.Enabled && src.Status == "scanning" {
					_ = s.StartSourceSync(src.SourceID)
				}
			}
		}
	}
}

// RefreshActiveSources loads enabled archive channel IDs into memory for live UpdateNewChannelMessage routing.
func (s *Service) RefreshActiveSources(ctx context.Context) {
	if s == nil || s.db == nil {
		return
	}
	sources, err := s.db.ListCatalogSources(ctx)
	if err != nil {
		return
	}
	keep := make(map[int64]bool, len(sources))
	for _, src := range sources {
		if src.Enabled && src.ChannelID > 0 {
			keep[src.ChannelID] = true
			s.activeSources.Store(src.ChannelID, true)
		}
	}
	s.activeSources.Range(func(k, _ any) bool {
		if id, ok := k.(int64); ok && !keep[id] {
			s.activeSources.Delete(id)
		}
		return true
	})
}

// AddSourceChannel resolves rawRef (-100... or @username), stores it in tg_catalog_sources,
// and starts a resumable newest-to-oldest Stage-1 archive backfill immediately.
func (s *Service) AddSourceChannel(ctx context.Context, rawRef string) (db.CatalogSource, error) {
	var empty db.CatalogSource
	if s == nil || s.db == nil || s.pool == nil {
		return empty, errors.New("catalog service unavailable")
	}
	ch, title, err := s.pool.ResolveChannelRef(ctx, rawRef)
	if err != nil {
		return empty, err
	}
	if logCh, lErr := s.pool.LogInputChannel(); lErr == nil && logCh != nil && logCh.ChannelID == ch.ChannelID {
		return empty, errors.New("channel is already configured as primary LOG_CHANNEL")
	}
	src, err := s.db.UpsertCatalogSource(ctx, strings.TrimSpace(rawRef), ch.ChannelID, title)
	if err != nil {
		return empty, err
	}
	s.activeSources.Store(src.ChannelID, true)
	if err := s.StartSourceSync(src.SourceID); err != nil {
		s.log.Warn("Auto-start archive channel sync failed", zap.Int64("source_id", src.SourceID), zap.Error(err))
	}
	if updated, gErr := s.db.GetCatalogSource(ctx, src.SourceID); gErr == nil && updated != nil {
		return *updated, nil
	}
	return src, nil
}

// ListSourceChannels returns all configured extra archive channels and the pending TMDB enrichment count.
func (s *Service) ListSourceChannels(ctx context.Context) ([]db.CatalogSource, int64, error) {
	if s == nil || s.db == nil {
		return []db.CatalogSource{}, 0, nil
	}
	sources, err := s.db.ListCatalogSources(ctx)
	if err != nil {
		return nil, 0, err
	}
	if sources == nil {
		sources = []db.CatalogSource{}
	}
	pending, _ := s.db.CountPendingTMDBSync(ctx)
	return sources, pending, nil
}

// RemoveSourceChannel stops any running backfill and deletes the archive channel and its indexed rows.
func (s *Service) RemoveSourceChannel(ctx context.Context, sourceID int64) error {
	if s == nil || s.db == nil || sourceID <= 0 {
		return nil
	}
	_ = s.PauseSourceSync(sourceID)
	src, _ := s.db.GetCatalogSource(ctx, sourceID)
	if err := s.db.DeleteCatalogSource(ctx, sourceID); err != nil {
		return err
	}
	if src != nil && src.ChannelID > 0 {
		s.activeSources.Delete(src.ChannelID)
	}
	return nil
}

// StartSourceSync starts or resumes the Stage-1 newest-to-oldest archive scan for sourceID.
func (s *Service) StartSourceSync(sourceID int64) error {
	if s == nil || s.db == nil || s.pool == nil {
		return errors.New("catalog service or Telegram pool unavailable")
	}
	src, err := s.db.GetCatalogSource(context.Background(), sourceID)
	if err != nil {
		return err
	}
	if src == nil {
		return errors.New("catalog source not found")
	}

	s.bgMu.Lock()
	parentCtx := s.bgCtx
	s.bgMu.Unlock()
	if parentCtx == nil {
		parentCtx = context.Background()
	}

	s.sourceMu.Lock()
	if _, already := s.sourceCancels[sourceID]; already {
		s.sourceMu.Unlock()
		return nil
	}
	scanCtx, cancel := context.WithCancel(parentCtx)
	s.sourceCancels[sourceID] = cancel
	s.sourceMu.Unlock()

	_ = s.db.UpdateCatalogSourceProgress(context.Background(), sourceID, src.MaxMsgID, src.ScanCursor, 0, "scanning", "")

	go func(initial db.CatalogSource) {
		defer func() {
			s.sourceMu.Lock()
			delete(s.sourceCancels, initial.SourceID)
			s.sourceMu.Unlock()
		}()
		s.runSourceBackfill(scanCtx, initial)
	}(*src)
	return nil
}

// PauseSourceSync cancels a running Stage-1 scan cleanly while saving its exact resume cursor.
func (s *Service) PauseSourceSync(sourceID int64) error {
	if s == nil {
		return nil
	}
	s.sourceMu.Lock()
	cancel, ok := s.sourceCancels[sourceID]
	s.sourceMu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
	if s.db != nil {
		if src, err := s.db.GetCatalogSource(context.Background(), sourceID); err == nil && src != nil && src.Status == "scanning" {
			_ = s.db.UpdateCatalogSourceProgress(context.Background(), sourceID, src.MaxMsgID, src.ScanCursor, 0, "paused", "")
		}
	}
	return nil
}

func (s *Service) runSourceBackfill(ctx context.Context, src db.CatalogSource) {
	primary := s.pool.Primary()
	if primary == nil || primary.API == nil {
		_ = s.db.UpdateCatalogSourceProgress(context.Background(), src.SourceID, src.MaxMsgID, src.ScanCursor, 0, "error", "primary Telegram bot unavailable")
		return
	}

	ch, err := primary.ResolveChannel(ctx, src.ChannelID)
	if err != nil {
		_ = s.db.UpdateCatalogSourceProgress(context.Background(), src.SourceID, src.MaxMsgID, src.ScanCursor, 0, "error", err.Error())
		return
	}

	maxID, probeErr := s.probeChannelMaxMsgID(ctx, primary.API, ch)
	if probeErr != nil {
		if errors.Is(probeErr, context.Canceled) {
			return
		}
		_ = s.db.UpdateCatalogSourceProgress(context.Background(), src.SourceID, src.MaxMsgID, src.ScanCursor, 0, "error", probeErr.Error())
		return
	}
	if maxID < src.MaxMsgID {
		maxID = src.MaxMsgID
	}
	if maxID <= 0 {
		_ = s.db.UpdateCatalogSourceProgress(context.Background(), src.SourceID, 0, 0, 0, "completed", "")
		return
	}

	// Scan newest-to-oldest across [stopFloor .. topCursor].
	// - First scan (MaxMsgID == 0): [1 .. maxID]
	// - Resumed scan (ScanCursor > 0): [1 .. ScanCursor] (plus catch-up [prevMax+1 .. maxID] if new posts arrived)
	// - Incremental re-sync after completion: [prevMax+1 .. newMax]
	stopFloor := 1
	topCursor := maxID
	if src.MaxMsgID > 0 {
		if src.ScanCursor > 0 && src.ScanCursor <= src.MaxMsgID {
			if maxID > src.MaxMsgID {
				// Catch up newly added messages first so latest uploads go live immediately.
				if err := s.scanDescendingRange(ctx, primary.API, ch, &src, maxID, maxID, src.MaxMsgID+1, false); err != nil {
					return
				}
			}
			topCursor = src.ScanCursor
		} else if src.Status == "completed" {
			if maxID <= src.MaxMsgID {
				_ = s.db.UpdateCatalogSourceProgress(ctx, src.SourceID, maxID, 0, 0, "completed", "")
				return
			}
			stopFloor = src.MaxMsgID + 1
		}
	}

	if err := s.scanDescendingRange(ctx, primary.API, ch, &src, maxID, topCursor, stopFloor, true); err != nil {
		return
	}
	s.TriggerTMDBEnricher()
}

func (s *Service) scanDescendingRange(
	ctx context.Context,
	api *tg.Client,
	ch *tg.InputChannel,
	src *db.CatalogSource,
	knownMax int,
	highID int,
	lowID int,
	markCompleted bool,
) error {
	const batchSize = 100
	cur := highID
	for cur >= lowID {
		if ctx.Err() != nil {
			_ = s.db.UpdateCatalogSourceProgress(context.Background(), src.SourceID, knownMax, cur, 0, "paused", "")
			return ctx.Err()
		}
		start := cur - batchSize + 1
		if start < lowID {
			start = lowID
		}
		ids := make([]int, 0, cur-start+1)
		for id := cur; id >= start; id-- {
			ids = append(ids, id)
		}

		msgs, err := s.fetchChannelMessagesWithBackoff(ctx, api, ch, ids)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				_ = s.db.UpdateCatalogSourceProgress(context.Background(), src.SourceID, knownMax, cur, 0, "paused", "")
				return err
			}
			_ = s.db.UpdateCatalogSourceProgress(context.Background(), src.SourceID, knownMax, cur, 0, "error", err.Error())
			return err
		}

		var batchIndexed int64
		for _, id := range ids {
			m := msgs[id]
			if m == nil || m.Media == nil {
				continue
			}
			res, iErr := s.IndexChannelMessageInChannel(ctx, src.ChannelID, m, true)
			if iErr != nil {
				s.log.Debug("Archive message index failed", zap.Int64("channel_id", src.ChannelID), zap.Int("msg_id", id), zap.Error(iErr))
				continue
			}
			if res != nil && res.Inserted {
				batchIndexed++
			}
		}

		nextCursor := start - 1
		if nextCursor < 1 {
			nextCursor = 0
		}
		status := "scanning"
		if markCompleted && nextCursor < lowID {
			status = "completed"
			nextCursor = 0
		}
		_ = s.db.UpdateCatalogSourceProgress(ctx, src.SourceID, knownMax, nextCursor, batchIndexed, status, "")
		src.ScanCursor = nextCursor
		cur = start - 1

		pause := 150 * time.Millisecond
		if s.pool != nil && s.pool.TotalActiveStreams() > 0 {
			pause = 2500 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			if cur >= lowID {
				_ = s.db.UpdateCatalogSourceProgress(context.Background(), src.SourceID, knownMax, cur, 0, "paused", "")
			}
			return ctx.Err()
		case <-time.After(pause):
		}
	}
	return nil
}

func (s *Service) fetchChannelMessagesWithBackoff(ctx context.Context, api *tg.Client, ch *tg.InputChannel, ids []int) (map[int]*tg.Message, error) {
	for attempt := 0; attempt < 5; attempt++ {
		msgs, err := s.fetchChannelMessages(ctx, api, ch, ids)
		if err == nil {
			return msgs, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if d, ok := tgerr.AsFloodWait(err); ok {
			wait := d + 1500*time.Millisecond
			if wait > 90*time.Second {
				return nil, err
			}
			s.log.Warn("Telegram FLOOD_WAIT during channel backfill, pausing", zap.Duration("wait", wait))
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
				continue
			}
		}
		// Transient RPC retry before failing batch.
		if attempt < 2 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * time.Second):
				continue
			}
		}
		return nil, err
	}
	return nil, errors.New("exhausted Telegram retries")
}

// probeChannelMaxMsgID finds the approximate/exact highest message ID in ch within ~15-20 batched
// channels.getMessages calls (bots cannot call messages.getHistory).
func (s *Service) probeChannelMaxMsgID(ctx context.Context, api *tg.Client, ch *tg.InputChannel) (int, error) {
	anchors := buildAnchorGrid()
	msgs, err := s.fetchChannelMessagesWithBackoff(ctx, api, ch, anchors)
	if err != nil {
		return 0, err
	}

	lowHit := 0
	for _, id := range anchors {
		if msgs[id] != nil && id > lowHit {
			lowHit = id
		}
	}
	if lowHit == 0 {
		// Fallback dense check [1..100] in case channel has only tiny IDs deleted selectively.
		dense := make([]int, 100)
		for i := range dense {
			dense[i] = i + 1
		}
		dMsgs, dErr := s.fetchChannelMessagesWithBackoff(ctx, api, ch, dense)
		if dErr != nil {
			return 0, dErr
		}
		for _, id := range dense {
			if dMsgs[id] != nil && id > lowHit {
				lowHit = id
			}
		}
		return lowHit, nil
	}

	highMiss := 0
	for _, id := range anchors {
		if id > lowHit {
			highMiss = id
			break
		}
	}
	// If even the highest grid anchor hit, double upward until an empty window is found.
	for highMiss == 0 {
		next := lowHit * 2
		win := consecutiveIDs(next, 100)
		wMsgs, wErr := s.fetchChannelMessagesWithBackoff(ctx, api, ch, win)
		if wErr != nil {
			return lowHit, wErr
		}
		hit := maxMsgIDInMap(wMsgs)
		if hit > lowHit {
			lowHit = hit
		} else {
			highMiss = next
		}
	}

	// Binary search [lowHit .. highMiss] using 100-msg windows to survive sparse deletions cleanly.
	lo := lowHit
	hi := highMiss
	for hi-lo > 100 {
		mid := lo + (hi-lo)/2
		winStart := mid - 49
		if winStart < 1 {
			winStart = 1
		}
		wMsgs, wErr := s.fetchChannelMessagesWithBackoff(ctx, api, ch, consecutiveIDs(winStart, 100))
		if wErr != nil {
			return lo, wErr
		}
		if hit := maxMsgIDInMap(wMsgs); hit > 0 {
			if hit > lo {
				lo = hit
			} else {
				lo = mid + 50
			}
		} else {
			hi = winStart - 1
		}
	}

	tailCount := hi - lo
	if tailCount > 0 {
		if tailCount > 100 {
			tailCount = 100
		}
		if tailMsgs, tErr := s.fetchChannelMessagesWithBackoff(ctx, api, ch, consecutiveIDs(lo+1, tailCount)); tErr == nil {
			if hit := maxMsgIDInMap(tailMsgs); hit > lo {
				lo = hit
			}
		}
	}
	return lo, nil
}

func buildAnchorGrid() []int {
	seen := make(map[int]struct{}, 100)
	var out []int
	add := func(id int) {
		if id <= 0 {
			return
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	for _, id := range []int{1, 10, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 20000, 35000, 50000, 75000} {
		add(id)
	}
	for id := 100000; id <= 1000000; id += 25000 {
		add(id)
	}
	for id := 1100000; id <= 5000000 && len(out) < 100; id += 100000 {
		add(id)
	}
	sort.Ints(out)
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

func consecutiveIDs(start, count int) []int {
	if start < 1 {
		start = 1
	}
	if count <= 0 {
		return nil
	}
	out := make([]int, count)
	for i := 0; i < count; i++ {
		out[i] = start + i
	}
	return out
}

func maxMsgIDInMap(msgs map[int]*tg.Message) int {
	maxID := 0
	for id, m := range msgs {
		if m != nil && id > maxID {
			maxID = id
		}
	}
	return maxID
}

// TriggerTMDBEnricher wakes the background Stage-2 TMDB enrichment worker non-blockingly.
func (s *Service) TriggerTMDBEnricher() {
	if s == nil || s.tmdbWake == nil {
		return
	}
	select {
	case s.tmdbWake <- struct{}{}:
	default:
	}
}

func (s *Service) runTMDBEnricherLoop(ctx context.Context) {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	// Kick off once at startup if backlog exists.
	s.drainTMDBQueue(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.tmdbWake:
			s.drainTMDBQueue(ctx)
		case <-ticker.C:
			s.drainTMDBQueue(ctx)
		}
	}
}

func (s *Service) drainTMDBQueue(ctx context.Context) {
	if s == nil || s.db == nil || s.tmdbKey() == "" {
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		batch, err := s.db.ListTitlesNeedingTMDB(ctx, 50)
		if err != nil || len(batch) == 0 {
			return
		}
		for _, title := range batch {
			if ctx.Err() != nil || s.tmdbKey() == "" {
				return
			}
			_ = s.enrichTitleSync(ctx, title)
			select {
			case <-ctx.Done():
				return
			case <-time.After(75 * time.Millisecond):
			}
		}
	}
}

func (s *Service) enrichTitleSync(ctx context.Context, title db.CatalogTitle) int64 {
	if s == nil || s.db == nil || title.ID <= 0 {
		return 0
	}
	key := s.tmdbKey()
	if key == "" {
		return 0
	}
	parsed := ParsedMedia{
		MediaType:      title.MediaType,
		Title:          title.Title,
		NormalizedName: title.NormalizedName,
		Year:           title.Year,
	}
	tmMeta, err := s.tmdb.Search(ctx, key, parsed)
	if err != nil {
		// Transient TMDB network error: leave needs_tmdb_sync = true so it retries cleanly later.
		return 0
	}
	if tmMeta == nil || tmMeta.TMDBID <= 0 {
		// Definitive miss on TMDB: mark synced so queue continues moving smoothly.
		id, _ := s.db.ApplyTitleTMDBEnrichment(ctx, title.ID, nil)
		return id
	}
	enriched := &db.CatalogTitle{
		MediaType: title.MediaType,
	}
	applyTMDBMetadataToTitle(enriched, title.MediaType, tmMeta)
	newID, aErr := s.db.ApplyTitleTMDBEnrichment(ctx, title.ID, enriched)
	if aErr != nil {
		s.log.Debug("Apply TMDB enrichment failed", zap.Int64("title_id", title.ID), zap.Error(aErr))
		return 0
	}
	return newID
}

func applyTMDBMetadataToTitle(title *db.CatalogTitle, mediaType string, tmMeta *TMDBMetadata) {
	if title == nil || tmMeta == nil || tmMeta.TMDBID <= 0 {
		return
	}
	title.CanonicalKey = "tmdb:" + mediaType + ":" + itoa64(tmMeta.TMDBID)
	if tmMeta.Title != "" {
		title.Title = tmMeta.Title
		if norm := NormalizeTitle(tmMeta.Title); norm != "" {
			title.NormalizedName = norm
		}
	}
	title.OriginalTitle = tmMeta.OriginalTitle
	if tmMeta.Year > 0 {
		title.Year = tmMeta.Year
	}
	title.Overview = tmMeta.Overview
	title.Rating = tmMeta.Rating
	title.Genres = tmMeta.Genres
	title.TMDBID = tmMeta.TMDBID
	title.PosterURL = tmMeta.PosterURL
	title.BackdropURL = tmMeta.BackdropURL
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
