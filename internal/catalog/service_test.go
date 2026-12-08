package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gotd/td/tg"

	"tg-dirl/internal/config"
	"tg-dirl/internal/db"
	tginternal "tg-dirl/internal/tg"
)

type fakeCatalogStore struct {
	mu           sync.Mutex
	titles       map[string]db.CatalogTitle
	filesByMsg   map[int]db.CatalogFile
	albumUpdates map[int64]int
	episodes     []db.CatalogEpisode
	subtitles    map[int]db.CatalogSubtitle
	sources      map[int64]db.CatalogSource
}

func newFakeCatalogStore() *fakeCatalogStore {
	return &fakeCatalogStore{
		titles:       make(map[string]db.CatalogTitle),
		filesByMsg:   make(map[int]db.CatalogFile),
		albumUpdates: make(map[int64]int),
		subtitles:    make(map[int]db.CatalogSubtitle),
		sources:      make(map[int64]db.CatalogSource),
	}
}

func (f *fakeCatalogStore) FindCatalogDuplicateForUpload(_ context.Context, tgDocID int64, keys []string, mediaType, normalizedName string, year, season, episode int, resolution string, incomingScore int, incomingSample bool, policy string) (*db.CatalogFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, cf := range f.filesByMsg {
		if tgDocID > 0 && cf.TGDocID == tgDocID && !cf.IsHidden {
			c := cf
			return &c, nil
		}
	}
	if incomingSample || policy == "keep_all_versions" {
		return nil, nil
	}
	for _, cf := range f.filesByMsg {
		if cf.IsHidden || cf.IsSample || cf.Season != season || cf.Episode != episode || cf.Resolution != resolution {
			continue
		}
		if cf.QualityScore >= incomingScore {
			for _, t := range f.titles {
				if t.ID == cf.TitleID {
					for _, k := range keys {
						if t.CanonicalKey == k || (t.MediaType == mediaType && t.NormalizedName == normalizedName && (t.Year == year || year == 0)) {
							c := cf
							return &c, nil
						}
					}
				}
			}
		}
	}
	return nil, nil
}

func (f *fakeCatalogStore) UpsertCatalogEntry(_ context.Context, title db.CatalogTitle, file db.CatalogFile, policy string) (db.UpsertCatalogResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	t, ok := f.titles[title.CanonicalKey]
	if !ok {
		title.ID = int64(len(f.titles) + 1)
		title.NeedsTMDBSync = title.TMDBID <= 0
		f.titles[title.CanonicalKey] = title
		t = title
	}
	file.TitleID = t.ID

	res := db.UpsertCatalogResult{
		TitleID:        t.ID,
		CanonicalMsgID: file.MsgID,
		Inserted:       true,
	}

	if policy != "keep_all_versions" && !file.IsSample {
		for id, existing := range f.filesByMsg {
			if existing.TitleID == t.ID && !existing.IsHidden && !existing.IsSample &&
				existing.Season == file.Season && existing.Episode == file.Episode && existing.Resolution == file.Resolution {
				if existing.QualityScore >= file.QualityScore {
					file.IsHidden = true
					res.HiddenNew = true
					res.CanonicalMsgID = existing.MsgID
				} else {
					existing.IsHidden = true
					f.filesByMsg[id] = existing
					res.ReplacedExisting = true
					res.HiddenMsgIDs = append(res.HiddenMsgIDs, id)
				}
			}
		}
	}
	f.filesByMsg[file.MsgID] = file
	return res, nil
}

func (f *fakeCatalogStore) UpdateTitleArtworkFromAlbum(ctx context.Context, groupedID int64, photoMsgID int) error {
	return f.UpdateTitleArtworkFromAlbumInChannel(ctx, 0, groupedID, photoMsgID)
}

func (f *fakeCatalogStore) UpdateTitleArtworkFromAlbumInChannel(_ context.Context, _ int64, groupedID int64, photoMsgID int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.albumUpdates[groupedID] = photoMsgID
	return nil
}

func (f *fakeCatalogStore) MarkCatalogFileDeleted(ctx context.Context, msgID int) error {
	return f.MarkCatalogFileDeletedInChannel(ctx, 0, msgID)
}

func (f *fakeCatalogStore) MarkCatalogFileDeletedInChannel(_ context.Context, _ int64, msgID int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.filesByMsg, msgID)
	return nil
}

func (f *fakeCatalogStore) CatalogWatermarks(context.Context) (int, int, error) {
	return 0, 0, nil
}
func (f *fakeCatalogStore) ListIndexedMsgIDs(context.Context, int) ([]int, error) { return nil, nil }
func (f *fakeCatalogStore) GetThumbInfo(context.Context, int) (*db.ThumbLookup, error) {
	return nil, nil
}
func (f *fakeCatalogStore) GetThumbInfoInChannel(context.Context, int64, int) (*db.ThumbLookup, error) {
	return nil, nil
}
func (f *fakeCatalogStore) UpsertCatalogSource(_ context.Context, ref string, chID int64, title string) (db.CatalogSource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := int64(len(f.sources) + 1)
	cs := db.CatalogSource{SourceID: id, ChannelRef: ref, ChannelID: chID, Title: title, Enabled: true, Status: "idle"}
	f.sources[id] = cs
	return cs, nil
}
func (f *fakeCatalogStore) ListCatalogSources(context.Context) ([]db.CatalogSource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.CatalogSource
	for _, s := range f.sources {
		out = append(out, s)
	}
	return out, nil
}
func (f *fakeCatalogStore) GetCatalogSource(_ context.Context, id int64) (*db.CatalogSource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sources[id]; ok {
		return &s, nil
	}
	return nil, nil
}
func (f *fakeCatalogStore) UpdateCatalogSourceProgress(_ context.Context, id int64, maxID, cursor int, delta int64, status, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sources[id]; ok {
		s.MaxMsgID = maxID
		s.ScanCursor = cursor
		s.IndexedFiles += delta
		s.Status = status
		s.LastError = lastErr
		f.sources[id] = s
	}
	return nil
}
func (f *fakeCatalogStore) DeleteCatalogSource(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sources, id)
	return nil
}
func (f *fakeCatalogStore) ListTitlesNeedingTMDB(_ context.Context, limit int) ([]db.CatalogTitle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.CatalogTitle
	for _, t := range f.titles {
		if t.NeedsTMDBSync {
			out = append(out, t)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
func (f *fakeCatalogStore) ApplyTitleTMDBEnrichment(_ context.Context, titleID int64, meta *db.CatalogTitle) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for oldKey, t := range f.titles {
		if t.ID == titleID {
			t.NeedsTMDBSync = false
			if meta != nil && meta.TMDBID > 0 {
				t.TMDBID = meta.TMDBID
				t.Title = meta.Title
				t.CanonicalKey = meta.CanonicalKey
				t.PosterURL = meta.PosterURL
				delete(f.titles, oldKey)
				f.titles[t.CanonicalKey] = t
			} else {
				f.titles[oldKey] = t
			}
			return titleID, nil
		}
	}
	return titleID, nil
}
func (f *fakeCatalogStore) CountPendingTMDBSync(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, t := range f.titles {
		if t.NeedsTMDBSync {
			n++
		}
	}
	return n, nil
}
func (f *fakeCatalogStore) GetCatalogHome(context.Context, string) (*db.CatalogHomeData, error) {
	return nil, nil
}
func (f *fakeCatalogStore) GetCatalogHomeScoped(context.Context, string, bool) (*db.CatalogHomeData, error) {
	return nil, nil
}
func (f *fakeCatalogStore) QueryCatalogTitles(context.Context, string, string, string, string, int, int) ([]db.CatalogTitle, int, error) {
	return nil, 0, nil
}
func (f *fakeCatalogStore) GetCatalogTitleDetail(_ context.Context, titleID int64, _ string) (*db.CatalogTitleDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.titles {
		if t.ID == titleID {
			var files []db.CatalogFile
			for _, cf := range f.filesByMsg {
				if cf.TitleID == titleID {
					files = append(files, cf)
				}
			}
			return &db.CatalogTitleDetail{Title: t, Files: files}, nil
		}
	}
	return nil, nil
}
func (f *fakeCatalogStore) UpsertWatchProgress(context.Context, string, int64, int, int64, int64) error {
	return nil
}
func (f *fakeCatalogStore) UpsertCatalogEpisodes(_ context.Context, eps []db.CatalogEpisode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.episodes = append(f.episodes, eps...)
	return nil
}
func (f *fakeCatalogStore) UpsertCatalogSubtitle(_ context.Context, sub db.CatalogSubtitle) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subtitles[sub.MsgID] = sub
	return nil
}
func (f *fakeCatalogStore) ListSimilarTitles(context.Context, int64, string, []int64, string, int) ([]db.CatalogTitle, error) {
	return nil, nil
}

func TestTMDBEnrichmentAndCrossUserDedup(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search/movie" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("api_key") != "tmdb-test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"id":1726,"title":"Iron Man","original_title":"Iron Man","overview":"Tony Stark builds an armored suit.","release_date":"2008-04-30","vote_average":7.6,"genre_ids":[28,878,12],"poster_path":"/78lPtwv72eTNqFW9COBYI0dWDJa.jpg","backdrop_path":"/cyecB7godJ6kNHGONFjUyVN9B5v.jpg"}]}`))
	}))
	defer ts.Close()

	cfg := &config.Config{
		DataDir:                t.TempDir(),
		TMDBAPIKey:             "tmdb-test-key",
		DuplicateEditionPolicy: "keep_best",
	}
	store := newFakeCatalogStore()
	svc := NewService(cfg, nil, store, nil, nil)
	svc.SetTMDBBaseURL(ts.URL)

	ctx := context.Background()

	// User 1 posts BluRay x265 10bit encode (score higher).
	msg1 := &tg.Message{
		ID: 101,
		Media: &tg.MessageMediaDocument{
			Video: true,
			Document: &tg.Document{
				ID:       100001,
				MimeType: "video/x-matroska",
				Size:     2_500_000_000,
				Attributes: []tg.DocumentAttributeClass{
					&tg.DocumentAttributeFilename{FileName: "Iron.Man.2008.1080p.BluRay.x265.10bit-Pahe.mkv"},
					&tg.DocumentAttributeVideo{Duration: 7560, W: 1920, H: 1080},
				},
			},
		},
	}
	res1, err := svc.IndexChannelMessage(ctx, msg1)
	if err != nil || res1 == nil || res1.HiddenNew {
		t.Fatalf("unexpected msg1 index result: res=%+v err=%v", res1, err)
	}
	if _, ok := store.titles["tmdb:movie:1726"]; !ok {
		t.Fatalf("expected TMDB canonical key tmdb:movie:1726, got titles: %+v", store.titles)
	}

	// Pre-forward check for User 2 uploading weaker WEB-DL 1080p encode of same movie -> must match existing msg 101!
	weakerMeta := &tginternal.FileMeta{
		DocID:       200002,
		FileName:    "Iron Man (2008) 1080p WEB-DL H264-YIFY.mp4",
		MimeType:    "video/mp4",
		Size:        1_900_000_000,
		Width:       1920,
		Height:      1080,
		DurationSec: 7560,
	}
	dupID, _, isDup := svc.FindExistingForUpload(ctx, weakerMeta)
	if !isDup || dupID != 101 {
		t.Fatalf("expected weaker 1080p duplicate to reuse msg 101 before forwarding, got isDup=%v id=%d", isDup, dupID)
	}

	// Higher quality 1080p REMUX must NOT be rejected by FindExistingForUpload — it upgrades the library!
	remuxMeta := &tginternal.FileMeta{
		DocID:       300003,
		FileName:    "Iron.Man.2008.1080p.REMUX.HEVC.Atmos.mkv",
		MimeType:    "video/x-matroska",
		Size:        18_000_000_000,
		Width:       1920,
		Height:      1080,
		DurationSec: 7560,
	}
	if _, _, dup := svc.FindExistingForUpload(ctx, remuxMeta); dup {
		t.Fatalf("expected higher-scoring 1080p REMUX to upgrade rather than be skipped")
	}

	// Different resolution (720p) must NOT be treated as same-resolution duplicate.
	hdMeta := &tginternal.FileMeta{
		DocID:       400004,
		FileName:    "Iron.Man.2008.720p.BluRay.x264.mkv",
		MimeType:    "video/x-matroska",
		Size:        950_000_000,
		Width:       1280,
		Height:      720,
		DurationSec: 7560,
	}
	if _, _, dup := svc.FindExistingForUpload(ctx, hdMeta); dup {
		t.Fatalf("expected distinct resolution 720p not to collide with 1080p edition")
	}

	// Album photo with grouped_id attaches artwork instead of creating a separate title.
	photoMsg := &tg.Message{
		ID:        102,
		GroupedID: 778899,
		Media: &tg.MessageMediaPhoto{
			Photo: &tg.Photo{
				ID:    999,
				Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "x", W: 800, H: 1200, Size: 50000}},
			},
		},
	}
	resPhoto, err := svc.IndexChannelMessage(ctx, photoMsg)
	if err != nil || resPhoto != nil {
		t.Fatalf("expected album photo not to create movie record, got res=%+v err=%v", resPhoto, err)
	}
	if store.albumUpdates[778899] != 102 {
		t.Fatalf("expected album photo 102 recorded on groupedID 778899, got %+v", store.albumUpdates)
	}
	if !strings.HasSuffix(store.titles["tmdb:movie:1726"].PosterURL, ".jpg") {
		t.Fatalf("expected TMDB poster URL on title, got %+v", store.titles["tmdb:movie:1726"])
	}
}

func TestSubtitleIndexingAndSeriesTMDBExtras(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search/tv":
			_, _ = w.Write([]byte(`{"results":[{"id":70523,"name":"Dark","original_name":"Dark","overview":"Time travel mystery.","first_air_date":"2017-12-01","vote_average":8.4,"genre_ids":[18,9648]}]}`))
		case "/tv/70523/season/1":
			_, _ = w.Write([]byte(`{"episodes":[{"episode_number":1,"name":"Secrets","overview":"A missing child.","air_date":"2017-12-01","still_path":"/ep1.jpg","runtime":52}]}`))
		case "/tv/70523":
			_, _ = w.Write([]byte(`{"credits":{"cast":[{"id":1,"name":"Louis Hofmann","character":"Jonas Kahnwald","profile_path":"/cast1.jpg"}]},"videos":{"results":[{"key":"rrwycJ08PSA","site":"YouTube","type":"Trailer"}]},"recommendations":{"results":[]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cfg := &config.Config{DataDir: t.TempDir(), TMDBAPIKey: "tmdb-test-key", DuplicateEditionPolicy: "keep_best"}
	store := newFakeCatalogStore()
	svc := NewService(cfg, nil, store, nil, nil)
	svc.SetTMDBBaseURL(ts.URL)
	ctx := context.Background()

	epMsg := &tg.Message{
		ID: 501,
		Media: &tg.MessageMediaDocument{
			Video: true,
			Document: &tg.Document{
				ID: 55001, MimeType: "video/x-matroska", Size: 1_500_000_000,
				Attributes: []tg.DocumentAttributeClass{
					&tg.DocumentAttributeFilename{FileName: "Dark.S01E01.1080p.WEB-DL.mkv"},
					&tg.DocumentAttributeVideo{Duration: 3120, W: 1920, H: 1080},
				},
			},
		},
	}
	res, err := svc.IndexChannelMessage(ctx, epMsg)
	if err != nil || res == nil {
		t.Fatalf("failed to index series episode: res=%+v err=%v", res, err)
	}

	subMsg := &tg.Message{
		ID: 502,
		Media: &tg.MessageMediaDocument{
			Document: &tg.Document{
				ID: 55002, MimeType: "application/x-subrip", Size: 42000,
				Attributes: []tg.DocumentAttributeClass{
					&tg.DocumentAttributeFilename{FileName: "Dark.S01E01.en.srt"},
				},
			},
		},
	}
	if _, err := svc.IndexChannelMessage(ctx, subMsg); err != nil {
		t.Fatalf("subtitle indexing failed: %v", err)
	}
	if store.subtitles[502].Language != "en" || store.subtitles[502].Season != 1 || store.subtitles[502].Episode != 1 {
		t.Fatalf("unexpected subtitle stored: %+v", store.subtitles[502])
	}

	extras, err := svc.DetailWithExtras(ctx, res.TitleID, "user:demo")
	if err != nil || extras == nil {
		t.Fatalf("DetailWithExtras failed: %v", err)
	}
	if len(store.episodes) != 1 || store.episodes[0].Name != "Secrets" {
		t.Fatalf("expected TMDB episode Secrets synced, got %+v", store.episodes)
	}
	if extras.TrailerURL != "https://www.youtube.com/watch?v=rrwycJ08PSA" || len(extras.Cast) != 1 {
		t.Fatalf("unexpected TMDB extras: %+v", extras)
	}
}

func TestMultiChannelFastBulkAndStage2TMDB(t *testing.T) {
	tmdbHits := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/search/movie" {
			tmdbHits++
			_, _ = w.Write([]byte(`{"results":[{"id":1726,"title":"Iron Man","original_title":"Iron Man","release_date":"2008-04-30","vote_average":7.6,"poster_path":"/iron.jpg"}]}`))
			return
		}
		if r.URL.Path == "/movie/1726" {
			_, _ = w.Write([]byte(`{"credits":{"cast":[]},"videos":{"results":[]},"recommendations":{"results":[]}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	cfg := &config.Config{DataDir: t.TempDir(), TMDBAPIKey: "tmdb-test-key", DuplicateEditionPolicy: "keep_best"}
	store := newFakeCatalogStore()
	svc := NewService(cfg, nil, store, nil, nil)
	svc.SetTMDBBaseURL(ts.URL)
	ctx := context.Background()

	const archiveChID int64 = 100550258
	msg := &tg.Message{
		ID: 550258,
		Media: &tg.MessageMediaDocument{
			Video: true,
			Document: &tg.Document{
				ID: 99887766, MimeType: "video/x-matroska", Size: 2_100_000_000,
				Attributes: []tg.DocumentAttributeClass{
					&tg.DocumentAttributeFilename{FileName: "Iron.Man.2008.1080p.WEB-DL.mkv"},
					&tg.DocumentAttributeVideo{Duration: 7560, W: 1920, H: 1080},
				},
			},
		},
	}
	res, err := svc.IndexChannelMessageInChannel(ctx, archiveChID, msg, true)
	if err != nil || res == nil || !res.Inserted {
		t.Fatalf("Stage-1 fastBulk failed: res=%+v err=%v", res, err)
	}
	if tmdbHits != 0 {
		t.Fatalf("expected fastBulk Stage-1 to skip synchronous TMDB calls, got %d hits", tmdbHits)
	}
	if store.filesByMsg[550258].ChannelID != archiveChID {
		t.Fatalf("expected file ChannelID %d, got %d", archiveChID, store.filesByMsg[550258].ChannelID)
	}
	if !strings.HasSuffix(svc.thumbPathInChannel(archiveChID, 550258), "c100550258_550258.jpg") {
		t.Fatalf("unexpected channel thumb path: %s", svc.thumbPathInChannel(archiveChID, 550258))
	}

	// Opening detail triggers lazy on-demand Stage-2 TMDB enrichment immediately.
	extras, err := svc.DetailWithExtras(ctx, res.TitleID, "user:demo")
	if err != nil || extras == nil || extras.Detail == nil {
		t.Fatalf("DetailWithExtras failed after fastBulk: %v", err)
	}
	if tmdbHits == 0 || extras.Detail.Title.TMDBID != 1726 {
		t.Fatalf("expected lazy Stage-2 TMDB enrichment, hits=%d title=%+v", tmdbHits, extras.Detail.Title)
	}
}

func TestIndexFlagsTinyCorruptStubAsSample(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir(), DuplicateEditionPolicy: "keep_best"}
	store := newFakeCatalogStore()
	svc := NewService(cfg, nil, store, nil, nil)
	ctx := context.Background()

	stubMsg := &tg.Message{
		ID: 549972,
		Media: &tg.MessageMediaDocument{
			Video: true,
			Document: &tg.Document{
				ID: 11223344, MimeType: "video/x-matroska", Size: 2,
				Attributes: []tg.DocumentAttributeClass{
					&tg.DocumentAttributeFilename{FileName: "Khel.Khel.Mein.2024.1080p.WEB-DL.mkv"},
				},
			},
		},
	}
	if _, err := svc.IndexChannelMessageInChannel(ctx, 2425607950, stubMsg, true); err != nil {
		t.Fatalf("unexpected error indexing stub: %v", err)
	}
	indexed, ok := store.filesByMsg[549972]
	if !ok || !indexed.IsSample {
		t.Fatalf("expected < 2 MiB stub video to be flagged IsSample=true, got %+v ok=%v", indexed, ok)
	}
}
