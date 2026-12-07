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
	if strings.Contains(zipHTML, `Open in External Player`) {
		t.Fatalf("archive watch output should not render video external players card")
	}
}
