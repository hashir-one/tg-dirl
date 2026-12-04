package tg

import (
	"context"
	"testing"
	"time"
)

func TestBotPoolAcquireLeastLoadedAndCooldown(t *testing.T) {
	botPrimary := &Worker{ID: "bot-primary", Kind: WorkerBot}
	botPrimary.healthy.Store(true)
	bot1 := &Worker{ID: "bot-1", Kind: WorkerBot}
	bot1.healthy.Store(true)
	bot2 := &Worker{ID: "bot-2", Kind: WorkerBot}
	bot2.healthy.Store(true)

	pool := &Pool{
		primary:    botPrimary,
		botWorkers: []*Worker{botPrimary, bot1, bot2},
	}

	relPrimary := botPrimary.AcquireStream()
	defer relPrimary()
	bot2.MarkCooldown(30 * time.Second)

	// botPrimary has 1 stream and bot2 is in cooldown, so AcquireWorker picks idle healthy bot-1.
	w, err := pool.AcquireWorker(nil)
	if err != nil {
		t.Fatalf("AcquireWorker failed: %v", err)
	}
	if w.ID != "bot-1" {
		t.Fatalf("expected least-loaded bot-1, got %s", w.ID)
	}

	// Excluding bot-1 leaves botPrimary (healthy, not excluded) ahead of cooled-down bot-2.
	w2, err := pool.AcquireWorker(map[string]bool{"bot-1": true})
	if err != nil {
		t.Fatalf("AcquireWorker failover failed: %v", err)
	}
	if w2.ID != "bot-primary" {
		t.Fatalf("expected failover bot-primary, got %s", w2.ID)
	}

	if got := pool.HealthyBotCount(); got != 3 {
		t.Fatalf("expected HealthyBotCount=3, got %d", got)
	}
}

func TestMediaResolverGetFallbackAcrossBots(t *testing.T) {
	botPrimary := &Worker{ID: "bot-primary", Kind: WorkerBot}
	botPrimary.healthy.Store(true)
	bot1 := &Worker{ID: "bot-1", Kind: WorkerBot}
	bot1.healthy.Store(true)

	pool := &Pool{
		primary:    botPrimary,
		botWorkers: []*Worker{botPrimary, bot1},
	}

	mr := NewMediaResolver(pool)
	want := &FileMeta{
		MsgID:    145,
		FileName: "movie-4k.mkv",
		Size:     3500 * 1024 * 1024,
		MimeType: "video/x-matroska",
	}
	mr.PrimeForWorker(want, "bot-1")

	got, err := mr.Get(context.Background(), 145)
	if err != nil {
		t.Fatalf("MediaResolver.Get failed: %v", err)
	}
	if got.FileName != want.FileName || got.Size != want.Size {
		t.Fatalf("unexpected FileMeta: %+v", got)
	}
}

func TestWorkerFloodWaitPacing(t *testing.T) {
	w := &Worker{ID: "bot-1", Kind: WorkerBot}
	w.NoteFloodWait(120 * time.Millisecond)

	start := time.Now()
	if err := w.WaitFlood(context.Background()); err != nil {
		t.Fatalf("WaitFlood returned error: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 90*time.Millisecond {
		t.Fatalf("expected WaitFlood to wait near 120ms, got %v", elapsed)
	}
}
