package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseChannelReference(t *testing.T) {
	tests := []struct {
		raw      string
		wantKind string
		wantVal  string
		wantErr  bool
	}{
		{"-1001912625578", "id", "1912625578", false},
		{"1912625578", "id", "1912625578", false},
		{"@aurora_archive", "username", "aurora_archive", false},
		{"https://t.me/aurora_archive", "username", "aurora_archive", false},
		{"https://t.me/+AbCdEf123", "invite", "AbCdEf123", false},
		{"+XyZ999", "invite", "XyZ999", false},
		{"", "", "", true},
		{"not_a_number", "", "", true},
	}
	for _, tc := range tests {
		kind, val, err := parseChannelReference(tc.raw)
		if (err != nil) != tc.wantErr {
			t.Fatalf("parseChannelReference(%q) err=%v wantErr=%v", tc.raw, err, tc.wantErr)
		}
		if kind != tc.wantKind || val != tc.wantVal {
			t.Fatalf("parseChannelReference(%q) = (%q,%q), want (%q,%q)", tc.raw, kind, val, tc.wantKind, tc.wantVal)
		}
	}
}

func TestLoadEnvValuesMergesAllWorkerTokens(t *testing.T) {
	dir := t.TempDir()
	env1 := filepath.Join(dir, ".env")
	env2 := filepath.Join(dir, ".env.koyeb")
	_ = os.WriteFile(env1, []byte("API_ID=12345\nAPI_HASH=abc\nBOT_TOKEN=111:AAA\n"), 0o600)
	_ = os.WriteFile(env2, []byte("BOT_TOKEN=222:BBB\nMULTI_TOKENS=333:CCC,444:DDD\n"), 0o600)

	got := loadEnvValues([]string{env1, env2})
	if got["API_ID"] != "12345" || got["API_HASH"] != "abc" {
		t.Fatalf("unexpected API creds: %+v", got)
	}
	if got["BOT_TOKEN"] != "111:AAA,222:BBB" {
		t.Fatalf("expected merged BOT_TOKEN, got %q", got["BOT_TOKEN"])
	}
	if got["MULTI_TOKENS"] != "333:CCC,444:DDD" {
		t.Fatalf("expected MULTI_TOKENS, got %q", got["MULTI_TOKENS"])
	}
}

func TestCollectBotsDeduplicatesUsernames(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "bots.txt")
	_ = os.WriteFile(f, []byte("\uFEFF@Worker2_bot\nhttps://t.me/Worker3_bot\nworker2_bot\n"), 0o600)

	bots, err := collectAndResolveBots(context.Background(), configOpts{
		botsArg:    "@aurorafiles_bot, Worker2_bot",
		tokensFile: f,
	}, map[string]string{})
	if err != nil {
		t.Fatalf("collectAndResolveBots failed: %v", err)
	}
	want := []string{"aurorafiles_bot", "Worker2_bot", "Worker3_bot"}
	if !reflect.DeepEqual(bots, want) {
		t.Fatalf("got bots=%v want=%v", bots, want)
	}
}
