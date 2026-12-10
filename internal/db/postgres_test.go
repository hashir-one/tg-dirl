package db

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestNilStoreSafety(t *testing.T) {
	var s *Store
	ctx := context.Background()

	if err := s.Ping(ctx); err == nil {
		t.Fatal("expected error pinging nil store")
	}
	if payload, err := s.LoadSettingsPayload(ctx, "node"); err != nil || payload != nil {
		t.Fatalf("expected (nil, nil) from nil store, got (%v, %v)", payload, err)
	}
	if err := s.SaveSettingsPayload(ctx, "node", []byte("{}")); err != nil {
		t.Fatalf("unexpected error saving on nil store: %v", err)
	}
	if err := s.UpsertUser(ctx, 1, 99, "u", "n"); err != nil {
		t.Fatalf("unexpected error upserting user on nil store: %v", err)
	}
	if err := s.FlushUsageDeltas(ctx, map[int]int64{1: 2}, map[int]int64{1: 100}, map[string]int64{"2026-12-04": 100}); err != nil {
		t.Fatalf("unexpected error flushing on nil store: %v", err)
	}
	sum, err := s.GetStatsSummary(ctx)
	if err != nil || sum.TotalFiles != 0 {
		t.Fatalf("unexpected stats summary on nil store: %+v err=%v", sum, err)
	}
}

func TestNormalizeSearchQuery(t *testing.T) {
	cases := map[string]string{
		"  Spider-Man: No Way Home ": "spider man no way home",
		"Schindler's List (1993)":    "schindlers list 1993",
		"Dune.Part.Two":              "dune part two",
		"":                           "",
	}
	for in, want := range cases {
		if got := normalizeSearchQuery(in); got != want {
			t.Fatalf("normalizeSearchQuery(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPostgresIntegrationWhenConfigured(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	s, err := Open(ctx, dsn, nil)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}
	defer func() {
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM tg_node_settings WHERE node_key = '__unit_test_node__'`)
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM tg_users WHERE user_id = 999999001`)
	}()

	wantPayload := []byte(`{"version":1}`)
	if err := s.SaveSettingsPayload(ctx, "__unit_test_node__", wantPayload); err != nil {
		t.Fatalf("SaveSettingsPayload failed: %v", err)
	}
	gotPayload, err := s.LoadSettingsPayload(ctx, "__unit_test_node__")
	if err != nil || string(gotPayload) != string(wantPayload) {
		t.Fatalf("LoadSettingsPayload got %q err=%v", string(gotPayload), err)
	}
	if err := s.UpsertUser(ctx, 999999001, 123456, "testuser", "Test"); err != nil {
		t.Fatalf("UpsertUser failed: %v", err)
	}
}
