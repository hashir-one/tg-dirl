package bot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/telegram/message/entity"
	"github.com/gotd/td/telegram/message/styling"
	"github.com/gotd/td/tg"

	"tg-dirl/internal/config"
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
	ownerMsg, _ := renderStyledTextForTest(t, h.buildStartStyled(2139560486))
	if !strings.Contains(ownerMsg, "/broadcast") || !strings.Contains(ownerMsg, "19 worker bots") {
		t.Fatalf("owner /start missing expected cluster info or commands:\n%s", ownerMsg)
	}
}
