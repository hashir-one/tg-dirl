package web

import (
	_ "embed"
	"encoding/json"
	"html"
	"strings"
)

//go:embed watch.html
var watchTemplateHTML string

//go:embed admin.html
var adminHTML []byte

// AdminHTML returns the embedded Admin Dashboard single-page application bytes.
func AdminHTML() ([]byte, error) {
	return adminHTML, nil
}

// WatchViewData holds sanitized values rendered into /watch/{token}.
type WatchViewData struct {
	BrandName       string
	FileName        string
	FormattedSize   string
	MimeType        string
	EngineTier      string
	StreamURL       string
	DownloadURL     string
	IsVideo         bool
	IsAudio         bool
	IsImage         bool
	VideoSourceType string
}

// RenderWatchHTML renders watch.html cleanly without html/template reflection bloat.
func RenderWatchHTML(d WatchViewData) string {
	safeBrand := html.EscapeString(d.BrandName)
	safeFile := html.EscapeString(d.FileName)
	safeSize := html.EscapeString(d.FormattedSize)
	safeMime := html.EscapeString(d.MimeType)
	safeEngine := html.EscapeString(d.EngineTier)
	safeStream := html.EscapeString(d.StreamURL)
	safeDL := html.EscapeString(d.DownloadURL)
	safeVType := html.EscapeString(d.VideoSourceType)

	ogType := "website"
	var mediaBlock string
	switch {
	case d.IsVideo:
		ogType = "video.other"
		mediaBlock = `<div class="player-wrap"><video id="player" controls playsinline preload="metadata"><source src="` +
			safeStream + `" type="` + safeVType + `">Your browser cannot play this video inline.</video></div>` +
			`<div class="codec-note" id="codecNote">If video plays without sound or fails inside the browser (common with MKV / HEVC / AC3 tracks), use <b>Open in VLC / MX / PotPlayer</b> or <b>Download .m3u Playlist</b> below.</div>`
	case d.IsAudio:
		mediaBlock = `<div class="audio-wrap"><audio id="player" controls preload="metadata"><source src="` +
			safeStream + `" type="` + safeMime + `"></audio></div>`
	case d.IsImage:
		mediaBlock = `<div class="image-wrap"><img src="` + safeStream + `" alt="` + safeFile + `"></div>`
	default:
		mediaBlock = `<div class="file-box"><div style="font-size:1.05rem;font-weight:600;margin-bottom:6px;">Direct File Ready</div><div style="color:var(--muted);font-size:0.88rem;">Use Direct Download below for IDM, FDM, Aria2, or browser resume support.</div></div>`
	}

	m3uBtn := ""
	extPlayers := ""
	if d.IsVideo || d.IsAudio {
		m3uBtn = `<button type="button" class="btn" id="m3uBtn">Download .m3u</button>`
		extPlayers = externalPlayersSectionHTML
	}

	jsStream, _ := json.Marshal(d.StreamURL)
	jsDL, _ := json.Marshal(d.DownloadURL)
	jsFile, _ := json.Marshal(d.FileName)

	replacer := strings.NewReplacer(
		"__BRAND__", safeBrand,
		"__FILENAME__", safeFile,
		"__SIZE__", safeSize,
		"__MIME__", safeMime,
		"__ENGINE__", safeEngine,
		"__OG_TYPE__", ogType,
		"__STREAM_URL__", safeStream,
		"__DOWNLOAD_URL__", safeDL,
		"__MEDIA_BLOCK__", mediaBlock,
		"__M3U_BTN__", m3uBtn,
		"__EXTERNAL_PLAYERS__", extPlayers,
		"__JS_STREAM_URL__", string(jsStream),
		"__JS_DOWNLOAD_URL__", string(jsDL),
		"__JS_FILENAME__", string(jsFile),
	)
	return replacer.Replace(watchTemplateHTML)
}

const externalPlayersSectionHTML = `<section class="ext-panel">
      <h2 class="ext-heading">Open in External Player (Mobile &amp; Desktop)</h2>
      <div class="player-grid">
        <button type="button" class="p-btn" data-player="vlc-android">VLC (Android)</button>
        <button type="button" class="p-btn" data-player="vlc">VLC (Desktop / iOS)</button>
        <button type="button" class="p-btn" data-player="mx">MX Player</button>
        <button type="button" class="p-btn" data-player="mxpro">MX Player Pro</button>
        <button type="button" class="p-btn" data-player="nplayer">nPlayer</button>
        <button type="button" class="p-btn" data-player="splayer">S Player</button>
        <button type="button" class="p-btn" data-player="km">KM Player</button>
        <button type="button" class="p-btn" data-player="potplayer">PotPlayer (PC)</button>
      </div>
    </section>`
