package web

import (
	"strings"
	"testing"
)

func TestRenderWatchHTMLVariantsAndEscaping(t *testing.T) {
	audioHTML := RenderWatchHTML(WatchViewData{
		BrandName:     "tg-dirl",
		FileName:      `track"<svg>.mp3`,
		FileExt:       "MP3",
		FormattedSize: "8.50 MiB",
		MimeType:      "audio/mpeg",
		EngineTier:    "Cluster Pool (19 worker bots • 2 nodes, 0-4 GB)",
		StreamURL:     "https://oracle.hxdev.in/stream/tok/track.mp3",
		DownloadURL:   "https://oracle.hxdev.in/dl/tok/track.mp3",
		IsAudio:       true,
	})
	if strings.Contains(audioHTML, `track"<svg>`) {
		t.Fatalf("unescaped audio filename rendered into HTML")
	}
	for _, want := range []string{`id="audioCard"`, `High-Bitrate Direct Audio`, `id="playerSource"`, `bento-deck"`, `VLC Player`} {
		if !strings.Contains(audioHTML, want) {
			t.Fatalf("expected %q in audio watch output", want)
		}
	}

	zipHTML := RenderWatchHTML(WatchViewData{
		BrandName:     "tg-dirl",
		FileName:      "backup.zip",
		FileExt:       "ZIP",
		FormattedSize: "1.20 GiB",
		MimeType:      "application/zip",
		EngineTier:    "Cluster Pool (19 worker bots • 2 nodes, 0-4 GB)",
		StreamURL:     "https://oracle.hxdev.in/stream/tok/backup.zip",
		DownloadURL:   "https://oracle.hxdev.in/dl/tok/backup.zip",
	})
	for _, want := range []string{`file-box-emblem">ZIP<`, `Ready for Multi-Thread Download`, `bento-deck bento-single`} {
		if !strings.Contains(zipHTML, want) {
			t.Fatalf("expected %q in archive watch output", want)
		}
	}
	if !strings.Contains(audioHTML, `send any movie/series file to the bot`) {
		t.Fatalf("expected bot auto-add & search tip in watch output")
	}
	if strings.Contains(zipHTML, `Open in External Player`) {
		t.Fatalf("archive watch output should not render video external players card")
	}
}

func TestRenderHomeHTMLStatsEscapingAndNoAdminLeak(t *testing.T) {
	rendered := RenderHomeHTML(HomeViewData{
		BrandName:      `Aurora<script>Flix`,
		StatusText:     "Cluster Online",
		IsOnline:       true,
		ServerOrigin:   "https://oracle.hxdev.in",
		BotUsername:    "AuroraFlixBot",
		TelegramBotURL: "https://t.me/AuroraFlixBot?start=app",
		AppVersion:     "1.0.0",
		APKDownloadURL: "/download/auroraflix.apk",
		APKSizeText:    "27.2 MB",
		APKSHA256:      "abc123def4567890fedcba",
		ReleaseNotes:   `Glossy Gold <img onerror=alert(1)> release`,
		MoviesCount:    "14,820",
		SeriesCount:    "3,140",
		IndexedFiles:   "550,258",
		RawMovies:      14820,
		RawSeries:      3140,
		RawFiles:       550258,
		HealthyBots:    20,
		ClusterNodes:   3,
		Year:           "2026",
		Updates: []PublicIndexItem{
			{
				Title:        "Dune: Part Two",
				MediaType:    "movie",
				Year:         2024,
				QualityLabel: "2160p HDR",
				PosterURL:    "https://image.tmdb.org/t/p/w342/poster.jpg",
				TimeAgo:      "3m ago",
			},
		},
	})

	if strings.Contains(rendered, `<script>Flix`) || strings.Contains(rendered, `<img onerror`) {
		t.Fatalf("unescaped user input rendered into home HTML")
	}
	if strings.Contains(rendered, "/admin") || strings.Contains(rendered, "/ops") || strings.Contains(rendered, "/sso/") {
		t.Fatalf("public home HTML must never contain admin or SSO paths")
	}
	collapsed := strings.Join(strings.Fields(rendered), " ")
	for _, want := range []string{
		"Download AuroraFlix APK",
		"v1.0.0 &bull; 27.2 MB",
		"https://t.me/AuroraFlixBot?start=app",
		"14,820",
		"3,140",
		"550,258",
		"Dune: Part Two",
		"2160p HDR",
		"3m ago",
		"SHA-256: abc123def456...",
		"goldSweep",
		"glass-panel",
		`data-theme="light"`,
		`id="bot-guide"`,
		"Type Any Movie Name",
		"automatically added to the AuroraFlix App",
		"Open @AuroraFlixBot",
	} {
		if !strings.Contains(rendered, want) && !strings.Contains(collapsed, want) {
			t.Fatalf("expected %q in rendered home HTML", want)
		}
	}

	adminBytes := AdminHTMLWithBase("/vault-99", "Aurora Ops")
	adminStr := string(adminBytes)
	if !strings.Contains(adminStr, `const ADMIN_BASE = "/vault-99";`) {
		t.Fatalf("expected dynamic ADMIN_BASE injection in admin HTML")
	}
	if strings.Contains(adminStr, `'/admin/api/`) || strings.Contains(adminStr, `"/admin/api/`) {
		t.Fatalf("hardcoded /admin/api path remained in admin HTML")
	}
}
