package tg

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/gotd/td/session"

	"tg-dirl/internal/config"
)

func TestSessionStringRoundTrip(t *testing.T) {
	ctx := context.Background()
	origStorage := &session.StorageMemory{}
	loader := session.Loader{Storage: origStorage}

	want := &session.Data{
		DC:        4,
		Addr:      "149.154.167.91:443",
		AuthKey:   []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10},
		AuthKeyID: []byte{11, 12, 13, 14, 15, 16, 17, 18},
		Salt:      987654321,
	}
	if err := loader.Save(ctx, want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	encoded, err := ExportSessionString(ctx, origStorage)
	if err != nil {
		t.Fatalf("ExportSessionString failed: %v", err)
	}

	importedStorage, err := ImportSessionString(ctx, encoded)
	if err != nil {
		t.Fatalf("ImportSessionString failed: %v", err)
	}

	got, err := (&session.Loader{Storage: importedStorage}).Load(ctx)
	if err != nil {
		t.Fatalf("Load imported failed: %v", err)
	}

	if got.DC != want.DC || got.Addr != want.Addr || got.Salt != want.Salt {
		t.Fatalf("session scalar mismatch: got %+v want %+v", got, want)
	}
	if !bytes.Equal(got.AuthKey, want.AuthKey) || !bytes.Equal(got.AuthKeyID, want.AuthKeyID) {
		t.Fatalf("session auth key mismatch")
	}

	if _, err := ImportSessionString(ctx, "not-valid-base64!!!"); err == nil {
		t.Fatal("expected error for invalid session string")
	}
}

func TestTieredWorkerSelectionAbove2GB(t *testing.T) {
	cfg := &config.Config{
		LargeFileThreshold: config.DefaultLargeFileThresholdBytes,
		UserSessionRouting: "above_2gb",
	}

	bot1 := &Worker{ID: "bot-primary", Kind: WorkerBot}
	bot1.healthy.Store(true)
	bot2 := &Worker{ID: "bot-1", Kind: WorkerBot}
	bot2.healthy.Store(true)

	pool := &Pool{
		cfg:        cfg,
		botWorkers: []*Worker{bot1, bot2},
	}

	// Small/<=2GB file picks bot pool, favoring least active streams.
	rel := bot1.AcquireStream()
	w, err := pool.AcquireWorker(500*1024*1024, nil)
	if err != nil {
		t.Fatalf("AcquireWorker(500MB) failed: %v", err)
	}
	if w.ID != "bot-1" {
		t.Fatalf("expected least-loaded bot-1, got %s", w.ID)
	}
	rel()

	// >2GB file without user session must return ErrUserSessionRequired.
	const size35GiB int64 = 3*1024*1024*1024 + 512*1024*1024
	if _, err := pool.AcquireWorker(size35GiB, nil); err != ErrUserSessionRequired {
		t.Fatalf("expected ErrUserSessionRequired for >2GB file, got %v", err)
	}

	// Add two user workers; verify >2GB routes to healthy user worker and respects cooldown.
	usr1 := &Worker{ID: "user-1", Kind: WorkerUser}
	usr1.healthy.Store(true)
	usr1.MarkCooldown(30 * time.Second)
	usr2 := &Worker{ID: "user-2", Kind: WorkerUser}
	usr2.healthy.Store(true)
	pool.usrWorkers = []*Worker{usr1, usr2}

	w, err = pool.AcquireWorker(size35GiB, nil)
	if err != nil {
		t.Fatalf("AcquireWorker(3.5GiB) failed: %v", err)
	}
	if w.ID != "user-2" {
		t.Fatalf("expected healthy user-2 (user-1 in cooldown), got %s", w.ID)
	}
}

func TestWebLoginManagerValidationAndChannelAuth(t *testing.T) {
	mgr := NewWebLoginManager(0, "")
	if _, err := mgr.Start(context.Background(), ""); err == nil {
		t.Fatal("expected error for blank phone")
	}
	if _, err := mgr.Start(context.Background(), "+15551234567"); err == nil {
		t.Fatal("expected error for missing API_ID/API_HASH")
	}
	if _, err := mgr.Submit(context.Background(), "nonexistent", "12345", ""); err == nil {
		t.Fatal("expected error for unknown login_id")
	}

	ca := &channelAuth{
		phone:    "+15550001111",
		codeCh:   make(chan string, 1),
		pwCh:     make(chan string, 1),
		promptCh: make(chan LoginState, 4),
	}
	ca.codeCh <- " 98765 "
	ca.pwCh <- "cloud-2fa"

	ctx := context.Background()
	p, err := ca.Phone(ctx)
	if err != nil || p != "+15550001111" {
		t.Fatalf("Phone got %q err=%v", p, err)
	}
	code, err := ca.Code(ctx, nil)
	if err != nil || code != "98765" {
		t.Fatalf("Code got %q err=%v", code, err)
	}
	if st := <-ca.promptCh; st.Status != "need_code" {
		t.Fatalf("expected need_code prompt, got %+v", st)
	}
	pw, err := ca.Password(ctx)
	if err != nil || pw != "cloud-2fa" {
		t.Fatalf("Password got %q err=%v", pw, err)
	}
	if st := <-ca.promptCh; st.Status != "need_password" {
		t.Fatalf("expected need_password prompt, got %+v", st)
	}
}

func TestMediaResolverGetFallbackToCachedUserWorker(t *testing.T) {
	bot1 := &Worker{ID: "bot-primary", Kind: WorkerBot}
	bot1.healthy.Store(true)
	usr1 := &Worker{ID: "user-1", Kind: WorkerUser}
	usr1.healthy.Store(true)

	pool := &Pool{
		primary:    bot1,
		botWorkers: []*Worker{bot1},
		usrWorkers: []*Worker{usr1},
	}

	mr := NewMediaResolver(pool)
	want := &FileMeta{
		MsgID:    145,
		FileName: "movie.mkv",
		Size:     2979892726,
		MimeType: "video/x-matroska",
	}
	// Primary bot cache miss; user-1 holds cached metadata (e.g. after supergroup fallback).
	mr.PrimeForWorker(want, "user-1")

	got, err := mr.Get(context.Background(), 145)
	if err != nil {
		t.Fatalf("MediaResolver.Get failed: %v", err)
	}
	if got.FileName != want.FileName || got.Size != want.Size {
		t.Fatalf("unexpected FileMeta: %+v", got)
	}
}

func TestWorkerFloodWaitPacing(t *testing.T) {
	w := &Worker{ID: "user-1", Kind: WorkerUser}
	w.NoteFloodWait(120 * time.Millisecond)

	start := time.Now()
	if err := w.WaitFlood(context.Background()); err != nil {
		t.Fatalf("WaitFlood returned error: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 90*time.Millisecond {
		t.Fatalf("expected WaitFlood to wait near 120ms, got %v", elapsed)
	}
}
