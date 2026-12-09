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
	"go.uber.org/zap"

	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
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
	if !ok || len(ikb.Rows) != 3 {
		t.Fatalf("expected 3 inline button rows, got %T (%v)", kb, kb)
	}
	if _, isCopy := ikb.Rows[0].Buttons[0].Type.(*tg.InlineButtonTypeCopy); !isCopy {
		t.Fatalf("expected first button type to be InlineButtonTypeCopy, got %T", ikb.Rows[0].Buttons[0].Type)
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

func TestHandlerRateLimitCommandParseAndBatchCollection(t *testing.T) {
	if got := parseCommand("/start@AuroraFlixBot app"); got != "/start" {
		t.Fatalf("parseCommand with mention = %q, want /start", got)
	}
	if got := parseCommand("  /LINK   123 "); got != "/link" {
		t.Fatalf("parseCommand uppercase = %q, want /link", got)
	}
	if got := parseCommand("   "); got != "" {
		t.Fatalf("parseCommand empty = %q, want empty", got)
	}

	privSender, isPriv := extractSenderAndPrivacy(&tg.Message{
		ID:     1,
		PeerID: &tg.PeerUser{UserID: 9001},
	})
	if privSender != 9001 || !isPriv {
		t.Fatalf("expected (9001, true), got (%d, %v)", privSender, isPriv)
	}
	chanSender, isChanPriv := extractSenderAndPrivacy(&tg.Message{
		ID:     2,
		PeerID: &tg.PeerChannel{ChannelID: 777},
		FromID: &tg.PeerUser{UserID: 9002},
	})
	if chanSender != 9002 || isChanPriv {
		t.Fatalf("expected (9002, false), got (%d, %v)", chanSender, isChanPriv)
	}

	msgsRes := &tg.MessagesChannelMessages{
		Messages: []tg.MessageClass{
			&tg.Message{ID: 10, Media: &tg.MessageMediaDocument{}},
			&tg.Message{ID: 11, Message: "plain text without media"},
			&tg.Message{ID: 12, Media: &tg.MessageMediaPhoto{}},
		},
	}
	collected := collectMessagesFromResult(msgsRes, []int{12, 11, 10})
	if len(collected) != 2 || collected[0].ID != 12 || collected[1].ID != 10 {
		t.Fatalf("unexpected collected batch media order/count: %+v", collected)
	}

	cfg := &config.Config{
		UserRateLimitPerMn: 2,
		OwnerIDs:           map[int64]struct{}{2139560486: {}},
	}
	h := NewHandler(cfg, zap.NewNop(), nil, nil, nil, nil, nil, nil, tg.NewUpdateDispatcher())

	// Non-owner bursts up to 2 calls/min then throttles; owner always passes.
	if !h.allowRate(5001) || !h.allowRate(5001) {
		t.Fatal("expected initial burst of 2 requests to be allowed")
	}
	if h.allowRate(5001) {
		t.Fatal("expected 3rd consecutive request to be rate limited")
	}
	for i := 0; i < 10; i++ {
		if !h.allowRate(2139560486) {
			t.Fatalf("expected owner to bypass rate limit at iter %d", i)
		}
	}

	// Concurrent allowRate calls under dynamic rate-limit change must remain race-free.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			_ = h.allowRate(6000 + id)
			_ = h.allowRate(6000 + id)
		}(int64(g))
	}
	wg.Wait()
}

