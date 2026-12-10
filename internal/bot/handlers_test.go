package bot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/telegram/message/entity"
	"github.com/gotd/td/telegram/message/styling"
	"github.com/gotd/td/tg"

	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
	"tg-dirl/internal/db"
	"tg-dirl/internal/state"
	tginternal "tg-dirl/internal/tg"
)

func renderStyledTextForTest(t *testing.T, opts []styling.StyledTextOption) (string, []tg.MessageEntityClass) {
	t.Helper()
	var eb entity.Builder
	if err := styling.Perform(&eb, opts...); err != nil {
		t.Fatalf("styling.Perform failed: %v", err)
	}
	msg, entities := eb.Complete()
	return msg, entities
}

func TestBuildMediaReplyAndCopyLengthGuard(t *testing.T) {
	cfg := &config.Config{
		BaseURL:           "https://oracle.hxdev.in",
		BrandName:         "tg-dirl",
		EnableWatchPlayer: true,
		WorkerRoutingMode: "split",
		LinkTTL:           24 * time.Hour,
	}
	h := &Handler{cfg: cfg}

	shortURL := "https://oracle.hxdev.in/dl/tok123/movie.mkv"
	res := &generatedLink{
		Meta: &tginternal.FileMeta{
			MsgID:    42,
			FileName: "movie.mkv",
			Size:     3 * 1024 * 1024 * 1024,
			MimeType: "video/x-matroska",
		},
		DownloadURL: shortURL,
		StreamURL:   "https://oracle.hxdev.in/stream/tok123/movie.mkv",
		WatchURL:    "https://oracle.hxdev.in/watch/tok123/movie.mkv",
		MetaURL:     "https://oracle.hxdev.in/meta/tok123/movie.mkv.metalink",
		TierLabel:   "Cluster Pool (19 worker bots • 2 nodes, 0-4 GB)",
	}

	opts, kb := h.buildMediaReply(res)
	body, entities := renderStyledTextForTest(t, opts)
	if !strings.Contains(body, "Direct Link Ready") || !strings.Contains(body, "Cluster Pool (19 worker bots") || !strings.Contains(body, shortURL) {
		t.Fatalf("unexpected rendered media reply:\n%s", body)
	}
	hasBlockquote := false
	for _, ent := range entities {
		if _, ok := ent.(*tg.MessageEntityBlockquote); ok {
			hasBlockquote = true
			break
		}
	}
	if !hasBlockquote {
		t.Fatalf("expected MessageEntityBlockquote in media reply")
	}

	ikb, ok := kb.(*tg.ReplyInlineMarkup)
	if !ok || len(ikb.Rows) != 4 {
		t.Fatalf("expected 4 inline button rows (including Download App row), got %T (%v)", kb, kb)
	}
	if _, isCopy := ikb.Rows[0].Buttons[0].Type.(*tg.InlineButtonTypeCopy); !isCopy {
		t.Fatalf("expected first button type to be InlineButtonTypeCopy, got %T", ikb.Rows[0].Buttons[0].Type)
	}
	appBtn, isCB := ikb.Rows[3].Buttons[0].Type.(*tg.InlineButtonTypeCallback)
	if !isCB || string(appBtn.Data) != callbackAppDownload {
		t.Fatalf("expected 4th row Download App callback %q, got %#v", callbackAppDownload, ikb.Rows[3].Buttons[0].Type)
	}
	if !strings.Contains(body, "automatically added to the AuroraFlix App") {
		t.Fatalf("expected auto-index instruction text in media reply:\n%s", body)
	}

	// URLs longer than 256 chars must fall back from Copy button cleanly so Telegram never rejects with BUTTON_COPY_TEXT_INVALID.
	longName := strings.Repeat("a", 260) + ".mkv"
	res.DownloadURL = "https://oracle.hxdev.in/dl/tok123/" + longName
	res.StreamURL = "https://oracle.hxdev.in/stream/tok123/" + longName
	_, longKB := h.buildMediaReply(res)
	longIkb := longKB.(*tg.ReplyInlineMarkup)
	for rIdx, row := range longIkb.Rows {
		for bIdx, btn := range row.Buttons {
			if _, isCopy := btn.Type.(*tg.InlineButtonTypeCopy); isCopy {
				t.Fatalf("unexpected Copy button at row %d col %d for >256-char URL", rIdx, bIdx)
			}
		}
	}
}

func TestStartAndClusterSummaryUI(t *testing.T) {
	n1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","bot_workers":9,"active_streams":0}`))
	}))
	defer n1.Close()

	n2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","ready":true,"mode":"worker","bot_workers":10,"active_streams":1}`))
	}))
	defer n2.Close()

	cfg := &config.Config{
		BaseURL:           "https://oracle.hxdev.in",
		BrandName:         "tg-dirl",
		WorkerRoutingMode: "split",
		WorkerNodes:       []string{n1.URL, n2.URL},
		OwnerIDs:          map[int64]struct{}{2139560486: {}},
	}
	nodes := state.NewNodePool(cfg.GetBaseURL, cfg.GetWorkerNodes())
	nodes.ProbeAll(context.Background())

	h := &Handler{cfg: cfg, nodes: nodes}
	ci := h.clusterInfo()
	if ci.RemoteOnline != 2 || ci.RemoteBots != 19 || !strings.Contains(ci.EngineLabel, "19 worker bots • 2 nodes") {
		t.Fatalf("unexpected clusterInfo: %+v", ci)
	}

	userMsg, _ := renderStyledTextForTest(t, h.buildStartStyled(999))
	if strings.Contains(userMsg, "/broadcast") {
		t.Fatalf("non-owner /start should not list owner commands:\n%s", userMsg)
	}
	if !strings.Contains(userMsg, "/app") {
		t.Fatalf("expected /app command in /start guide:\n%s", userMsg)
	}
	ownerMsg, _ := renderStyledTextForTest(t, h.buildStartStyled(2139560486))
	if !strings.Contains(ownerMsg, "/broadcast") || !strings.Contains(ownerMsg, "/setapp") || !strings.Contains(ownerMsg, "19 worker bots") {
		t.Fatalf("owner /start missing expected cluster info or commands:\n%s", ownerMsg)
	}
}

func TestDynamicAdminSSOReplyAndAppReleaseCard(t *testing.T) {
	cfg := &config.Config{
		BaseURL:      "https://oracle.hxdev.in",
		BrandName:    "tg-dirl",
		AdminPath:    "/ops",
		AppVersion:   "1.0.5",
		AppAPKSize:   28 * 1024 * 1024,
		AppAPKSHA256: "abcdef0123456789abcdef0123456789",
	}
	signer := tgcrypto.NewSigner([]byte("bot-sso-secret-test-key-32bytes!"))
	h := &Handler{cfg: cfg, signer: signer}

	// Verify /start inline keyboard carries callback app:download + website button.
	startKB, ok := h.buildStartMarkup().(*tg.ReplyInlineMarkup)
	if !ok || len(startKB.Rows) == 0 || len(startKB.Rows[0].Buttons) != 2 {
		t.Fatalf("unexpected /start inline markup: %#v", h.buildStartMarkup())
	}
	cbBtn, ok := startKB.Rows[0].Buttons[0].Type.(*tg.InlineButtonTypeCallback)
	if !ok || string(cbBtn.Data) != callbackAppDownload {
		t.Fatalf("expected callback button %q, got %#v", callbackAppDownload, startKB.Rows[0].Buttons[0].Type)
	}

	// Verify /admin emits dynamic single-use /sso/{token} links without static /admin path.
	opts1, kb1, err := h.buildDynamicAdminReply(2139560486)
	if err != nil {
		t.Fatal(err)
	}
	opts2, _, err := h.buildDynamicAdminReply(2139560486)
	if err != nil {
		t.Fatal(err)
	}
	body1, _ := renderStyledTextForTest(t, opts1)
	body2, _ := renderStyledTextForTest(t, opts2)
	if body1 == body2 {
		t.Fatalf("expected each /admin invocation to produce a distinct dynamic SSO URL")
	}
	if strings.Contains(body1, "/admin") || !strings.Contains(body1, "https://oracle.hxdev.in/sso/") {
		t.Fatalf("unexpected dynamic /admin output:\n%s", body1)
	}
	adminKB, ok := kb1.(*tg.ReplyInlineMarkup)
	if !ok || len(adminKB.Rows) != 1 {
		t.Fatalf("expected dynamic SSO URL button")
	}

	// Verify /app download card formatting + direct HTTPS button.
	appOpts, appKB := h.buildAppDownloadReply(cfg.GetAppReleaseInfo())
	appBody, _ := renderStyledTextForTest(t, appOpts)
	if !strings.Contains(appBody, "AuroraFlix Android App (v1.0.5)") || !strings.Contains(appBody, "SHA-256: abcdef0123456789...") {
		t.Fatalf("unexpected /app download card:\n%s", appBody)
	}
	appIkb := appKB.(*tg.ReplyInlineMarkup)
	urlBtn := appIkb.Rows[0].Buttons[0].Type.(*tg.InlineButtonTypeURL)
	if urlBtn.URL != "https://oracle.hxdev.in/download/auroraflix.apk" {
		t.Fatalf("unexpected APK download URL button: %q", urlBtn.URL)
	}
}

type fakeCatalogSearcher struct {
	mu      sync.Mutex
	queries []string
	titles  []db.CatalogTitle
	details map[int64]*db.CatalogTitleDetail
}

func (f *fakeCatalogSearcher) Search(_ context.Context, q, _, _, _ string, _, _ int) ([]db.CatalogTitle, int, error) {
	f.mu.Lock()
	f.queries = append(f.queries, q)
	f.mu.Unlock()
	ql := strings.ToLower(strings.TrimSpace(q))
	var out []db.CatalogTitle
	for _, t := range f.titles {
		if strings.Contains(strings.ToLower(t.Title), ql) {
			out = append(out, t)
		}
	}
	return out, len(out), nil
}

func (f *fakeCatalogSearcher) Detail(_ context.Context, titleID int64, _ string) (*db.CatalogTitleDetail, error) {
	return f.details[titleID], nil
}

func TestCatalogSearchReplyLinksSwitcherAndDownloadAppButton(t *testing.T) {
	fs := &fakeCatalogSearcher{
		titles: []db.CatalogTitle{
			{ID: 101, MediaType: "movie", Title: "Iron Man", Year: 2008, Rating: 7.9},
			{ID: 102, MediaType: "movie", Title: "Iron Man 2", Year: 2010, Rating: 7.0},
		},
		details: map[int64]*db.CatalogTitleDetail{
			101: {
				Title: db.CatalogTitle{ID: 101, MediaType: "movie", Title: "Iron Man", Year: 2008, Rating: 7.9},
				Files: []db.CatalogFile{
					{ChannelID: 0, MsgID: 501, FileName: "Iron.Man.2008.1080p.mkv", Size: 2_400_000_000, Resolution: "1080p"},
					{ChannelID: 2425607950, MsgID: 88, FileName: "Iron.Man.2008.720p.mkv", Size: 1_200_000_000, Resolution: "720p"},
				},
			},
			102: {
				Title: db.CatalogTitle{ID: 102, MediaType: "movie", Title: "Iron Man 2", Year: 2010},
				Files: []db.CatalogFile{
					{ChannelID: 0, MsgID: 505, FileName: "Iron.Man.2.2010.1080p.mkv", Size: 2_600_000_000, Resolution: "1080p"},
				},
			},
		},
	}

	cfg := &config.Config{
		BaseURL:           "https://oracle.hxdev.in",
		BrandName:         "AuroraFlix",
		EnableWatchPlayer: true,
		LinkTTL:           24 * time.Hour,
	}
	signer := tgcrypto.NewSigner([]byte("bot-search-test-secret-32bytes!"))
	h := &Handler{cfg: cfg, signer: signer, searcher: fs}

	// Year-suffixed user query "Iron Man 2008" strips trailing year and picks 2008 release first.
	hits, err := h.searchCatalogSmart(context.Background(), "Iron Man 2008")
	if err != nil || len(hits) != 2 || hits[0].ID != 101 {
		t.Fatalf("expected 2008 hit prioritized, got hits=%+v err=%v", hits, err)
	}

	// Build archive-channel edition (#1) reply and verify Download, Watch, callback switcher, and Download App CTA.
	detail := fs.details[101]
	opts, kb, err := h.buildCatalogHitReply(42, detail, hits, 1)
	if err != nil {
		t.Fatalf("buildCatalogHitReply failed: %v", err)
	}
	body, entities := renderStyledTextForTest(t, opts)
	for _, want := range []string{
		"Iron Man (2008)",
		"https://oracle.hxdev.in/dl/",
		"Open Web Player",
		"automatically add it to the AuroraFlix App",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in catalog hit reply:\n%s", want, body)
		}
	}
	hasWatchEntity := false
	for _, ent := range entities {
		if tu, ok := ent.(*tg.MessageEntityTextURL); ok && strings.HasPrefix(tu.URL, "https://oracle.hxdev.in/watch/") {
			hasWatchEntity = true
			break
		}
	}
	if !hasWatchEntity {
		t.Fatalf("expected MessageEntityTextURL pointing to /watch/ in entities: %+v", entities)
	}

	// Extract signed token from Download URL and verify ChannelID 2425607950 was encoded.
	dlIdx := strings.Index(body, "https://oracle.hxdev.in/dl/")
	rest := body[dlIdx+len("https://oracle.hxdev.in/dl/"):]
	tok := strings.SplitN(rest, "/", 2)[0]
	chID, msgID, vErr := signer.VerifyWithChannel(tok)
	if vErr != nil || chID != 2425607950 || msgID != 88 {
		t.Fatalf("expected archive target (2425607950, 88), got (%d, %d) err=%v", chID, msgID, vErr)
	}
	if arg := stripCommandArg("/search@AuroraFlixBot Iron Man 2008"); arg != "Iron Man 2008" {
		t.Fatalf("stripCommandArg mismatch: %q", arg)
	}
	if longCB := encodeCatalogCallback(999999999, 12, []int64{100001, 100002, 100003, 100004, 100005, 100006, 100007, 100008}); len(longCB) > maxCallbackBytes {
		t.Fatalf("expected bounded callback <= %d bytes, got %d (%q)", maxCallbackBytes, len(longCB), string(longCB))
	}

	ikb := kb.(*tg.ReplyInlineMarkup)
	var sawCatalogSwitch, sawAppBtn bool
	for _, row := range ikb.Rows {
		for _, btn := range row.Buttons {
			if cb, ok := btn.Type.(*tg.InlineButtonTypeCallback); ok {
				if len(cb.Data) > maxCallbackBytes {
					t.Fatalf("callback data exceeds 64-byte Telegram limit: %d (%q)", len(cb.Data), string(cb.Data))
				}
				if string(cb.Data) == callbackAppDownload {
					sawAppBtn = true
				}
				if strings.HasPrefix(string(cb.Data), callbackCatalogPrefix) {
					sawCatalogSwitch = true
					tid, fIdx, sibs, parsed := parseCatalogCallback(string(cb.Data))
					if !parsed || tid <= 0 || fIdx < 0 || len(sibs) != 2 {
						t.Fatalf("failed round-tripping callback %q", string(cb.Data))
					}
				}
			}
		}
	}
	if !sawCatalogSwitch || !sawAppBtn {
		t.Fatalf("expected both catalog switch callback and Download App callback buttons (switch=%v app=%v)", sawCatalogSwitch, sawAppBtn)
	}

	// Zero-match fallback tells user to send file to auto-add to app + shows Download App CTA.
	missOpts, missKB := h.buildCatalogMissReply("Unknown Movie")
	missBody, _ := renderStyledTextForTest(t, missOpts)
	if !strings.Contains(missBody, "Unknown Movie") || !strings.Contains(missBody, "automatically add it to the AuroraFlix App") {
		t.Fatalf("unexpected zero-match fallback reply:\n%s", missBody)
	}
	missIkb := missKB.(*tg.ReplyInlineMarkup)
	appCB := missIkb.Rows[0].Buttons[0].Type.(*tg.InlineButtonTypeCallback)
	if string(appCB.Data) != callbackAppDownload {
		t.Fatalf("expected Download App callback on miss reply, got %q", string(appCB.Data))
	}
}
