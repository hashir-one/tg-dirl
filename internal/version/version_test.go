package version

import (
	"runtime/debug"
	"testing"
)

func TestResolveInfoPrecedenceAndFormatting(t *testing.T) {
	bi := &debug.BuildInfo{
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "11223344556677889900"},
			{Key: "vcs.time", Value: "2026-12-09T07:00:00Z"},
			{Key: "vcs.modified", Value: "true"},
		},
	}

	// 1. Explicit ldflags win over env vars and embedded VCS metadata.
	got := resolveInfo("2.1.0", "ABCDEF1234567890", "2026-12-09T08:00:00Z", func(k string) string {
		if k == "KOYEB_GIT_SHA" {
			return "9999999999"
		}
		return ""
	}, bi)
	if got.Version != "2.1.0" || got.Commit != "abcdef1" || got.Label != "v2.1.0 (abcdef1*)" {
		t.Fatalf("unexpected ldflags result: %+v", got)
	}
	if got.BuildTime != "2026-12-09T08:00:00Z" || !got.Dirty {
		t.Fatalf("unexpected metadata: %+v", got)
	}

	// 2. Platform env var (KOYEB_GIT_SHA) fills commit when Dockerfile omits .git.
	gotEnv := resolveInfo("2.1.0", "", "", func(k string) string {
		if k == "KOYEB_GIT_SHA" {
			return "39AAC29deadbeef1234"
		}
		return ""
	}, nil)
	if gotEnv.Commit != "39aac29" || gotEnv.Label != "v2.1.0 (39aac29)" {
		t.Fatalf("unexpected Koyeb env fallback result: %+v", gotEnv)
	}

	// 3. VCS build info fallback when neither ldflags nor env vars exist.
	gotBI := resolveInfo("2.1.0", "", "", func(string) string { return "" }, bi)
	if gotBI.Commit != "1122334" || gotBI.BuildTime != "2026-12-09T07:00:00Z" {
		t.Fatalf("unexpected buildinfo fallback result: %+v", gotBI)
	}

	// 4. Clean fallback when no commit source is available.
	gotBare := resolveInfo("2.1.0", "", "", func(string) string { return "" }, nil)
	if gotBare.Commit != "" || gotBare.Label != "v2.1.0" {
		t.Fatalf("unexpected bare fallback: %+v", gotBare)
	}
}

func TestCommitMatchesPrefix(t *testing.T) {
	if !CommitMatches("39aac29", "39aac29deadbeef1234567890") {
		t.Fatal("expected short/full commit prefix match")
	}
	if CommitMatches("39aac29", "58f6f69deadbeef") {
		t.Fatal("expected mismatch for different commits")
	}
	if CommitMatches("", "39aac29") || CommitMatches("unknown", "unknown") {
		t.Fatal("expected false when commit is empty or unknown")
	}
}
