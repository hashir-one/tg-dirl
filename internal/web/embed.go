package web

import (
	_ "embed"
	"encoding/json"
	"html"
	"strings"
)

//go:embed watch.html
var watchTemplateHTML string

//go:embed home.html
var homeTemplateHTML string

//go:embed admin.html
var adminHTML []byte

// AdminHTML returns the embedded Admin Dashboard single-page application bytes.
func AdminHTML() ([]byte, error) {
	return AdminHTMLWithBase("/ops", "tg-dirl"), nil
}

// AdminHTMLWithBase returns admin.html with dynamic ADMIN_BASE and brand injected.
func AdminHTMLWithBase(adminPath, brandName string) []byte {
	jsBase, _ := json.Marshal(adminPath)
	safeBrand := html.EscapeString(brandName)
	if strings.TrimSpace(safeBrand) == "" {
		safeBrand = "tg-dirl"
	}
	replacer := strings.NewReplacer(
		"__JS_ADMIN_BASE__", string(jsBase),
		"__ADMIN_BRAND__", safeBrand,
	)
	return []byte(replacer.Replace(string(adminHTML)))
}

// HomeViewData holds sanitized values rendered into GET / on AuroraFlix.
type HomeViewData struct {
	BrandName       string
	StatusText      string
	IsOnline        bool
	MaintenanceMode bool
	ServerOrigin    string
	BotUsername     string
	TelegramBotURL  string
	AppVersion      string
	APKDownloadURL  string
	APKSizeText     string
	APKSHA256       string
	ReleaseNotes    string
	MoviesCount     string
	SeriesCount     string
	IndexedFiles    string
	HealthyBots     int
	ClusterNodes    int
	Year            string
}

// RenderHomeHTML renders the Obsidian & Glossy Gold AuroraFlix showcase & APK download site.
func RenderHomeHTML(d HomeViewData) string {
	displayBrand := strings.TrimSpace(d.BrandName)
	if displayBrand == "" || strings.EqualFold(displayBrand, "tg-dirl") {
		displayBrand = "AuroraFlix"
	}
	safeBrand := html.EscapeString(displayBrand)
	safeStatus := html.EscapeString(d.StatusText)
	if safeStatus == "" {
		safeStatus = "Online & Ready"
	}
	dotClass := ""
	if d.MaintenanceMode || !d.IsOnline {
		dotClass = "warn"
	}
	safeVer := html.EscapeString(d.AppVersion)
	if safeVer == "" {
		safeVer = "1.0.0"
	}
	safeOrigin := html.EscapeString(d.ServerOrigin)
	year := html.EscapeString(d.Year)
	if year == "" {
		year = "2026"
	}
	movies := html.EscapeString(d.MoviesCount)
	if movies == "" {
		movies = "0"
	}
	series := html.EscapeString(d.SeriesCount)
	if series == "" {
		series = "0"
	}
	files := html.EscapeString(d.IndexedFiles)
	if files == "" {
		files = "0"
	}
	bots := d.HealthyBots
	if bots < 0 {
		bots = 0
	}
	nodes := d.ClusterNodes
	if nodes < 1 {
		nodes = 1
	}

	dlIcon := `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></svg>`
	tgIcon := `<svg viewBox="0 0 24 24" fill="currentColor"><path d="M21.94 3.46a1.1 1.1 0 0 0-1.15-.16L2.46 10.67a1.08 1.08 0 0 0 .06 2.02l4.7 1.56 1.8 5.75a1.05 1.05 0 0 0 1.76.43l2.63-2.6 4.74 3.5a1.1 1.1 0 0 0 1.73-.66l2.6-16.1a1.1 1.1 0 0 0-.54-1.11zM9.2 13.73l8.67-5.58-6.98 6.64-.31 3.1-1.38-4.16z"/></svg>`

	headerDLBtn := `<a class="btn btn-gold btn-sm btn-disabled" href="#install">APK Pending</a>`
	heroDLBtn := `<span class="btn btn-gold btn-disabled">` + dlIcon + `<span>APK Upload Pending</span></span>`
	if strings.TrimSpace(d.APKDownloadURL) != "" {
		safeDL := html.EscapeString(d.APKDownloadURL)
		headerDLBtn = `<a class="btn btn-gold btn-sm" href="` + safeDL + `">` + dlIcon + `<span>Download APK</span></a>`
		sizeSuffix := ""
		if strings.TrimSpace(d.APKSizeText) != "" {
			sizeSuffix = " &bull; " + html.EscapeString(d.APKSizeText)
		}
		heroDLBtn = `<a class="btn btn-gold" href="` + safeDL + `">` + dlIcon + `<span>Download AuroraFlix APK (v` + safeVer + sizeSuffix + `)</span></a>`
	}

	heroTGBtn := `<a class="btn" href="#install">` + tgIcon + `<span>Send /app in Telegram</span></a>`
	if strings.TrimSpace(d.TelegramBotURL) != "" {
		safeTG := html.EscapeString(d.TelegramBotURL)
		label := "Get APK via Telegram"
		if strings.TrimSpace(d.BotUsername) != "" {
			label = "Get via @" + html.EscapeString(d.BotUsername)
		}
		heroTGBtn = `<a class="btn" href="` + safeTG + `" target="_blank" rel="noopener noreferrer">` + tgIcon + `<span>` + label + `</span></a>`
	}

	apkSizeChip := ""
	if strings.TrimSpace(d.APKSizeText) != "" {
		apkSizeChip = `<span class="chip">Size: ` + html.EscapeString(d.APKSizeText) + `</span>`
	}
	apkSHAChip := ""
	if sha := strings.TrimSpace(d.APKSHA256); sha != "" {
		shortSHA := sha
		if len(shortSHA) > 12 {
			shortSHA = shortSHA[:12] + "..."
		}
		apkSHAChip = `<button type="button" class="chip chip-btn" id="copyShaBtn" title="Copy full SHA-256 checksum">SHA-256: ` + html.EscapeString(shortSHA) + `</button>`
	}

	releaseNotesHTML := ""
	if notes := strings.TrimSpace(d.ReleaseNotes); notes != "" {
		releaseNotesHTML = `<div class="release-note"><strong>What's new in v` + safeVer + `:</strong> ` + html.EscapeString(notes) + `</div>`
	}

	clusterBadge := "Live Cluster"
	if bots > 0 {
		clusterBadge = html.EscapeString(strings.ReplaceAll(strings.TrimSpace(
			strings.Join([]string{strconvItoa(bots), "Bots Live"}, " ")), "  ", " "))
	}

	jsOrigin, _ := json.Marshal(d.ServerOrigin)
	jsSHA, _ := json.Marshal(strings.TrimSpace(d.APKSHA256))

	replacer := strings.NewReplacer(
		"__TITLE_BRAND__", safeBrand,
		"__BRAND__", safeBrand,
		"__STATUS_DOT_CLASS__", dotClass,
		"__STATUS_TEXT__", safeStatus,
		"__HEADER_DL_BTN__", headerDLBtn,
		"__HERO_DL_BTN__", heroDLBtn,
		"__HERO_TG_BTN__", heroTGBtn,
		"__APP_VERSION__", safeVer,
		"__APK_SIZE_CHIP__", apkSizeChip,
		"__APK_SHA_CHIP__", apkSHAChip,
		"__SERVER_ORIGIN__", safeOrigin,
		"__RELEASE_NOTES_HTML__", releaseNotesHTML,
		"__CLUSTER_BADGE__", clusterBadge,
		"__STAT_MOVIES__", movies,
		"__STAT_SERIES__", series,
		"__STAT_FILES__", files,
		"__STAT_BOTS__", strconvItoa(bots),
		"__STAT_NODES__", strconvItoa(nodes),
		"__YEAR__", year,
		"__JS_SERVER_ORIGIN__", string(jsOrigin),
		"__JS_APK_SHA256__", string(jsSHA),
	)
	return replacer.Replace(homeTemplateHTML)
}

func strconvItoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// WatchViewData holds sanitized values rendered into /watch/{token}.
type WatchViewData struct {
	BrandName       string
	FileName        string
	FileExt         string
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
	extBadge := strings.TrimSpace(d.FileExt)
	if extBadge == "" {
		switch {
		case d.IsVideo:
			extBadge = "VIDEO"
		case d.IsAudio:
			extBadge = "AUDIO"
		case d.IsImage:
			extBadge = "IMAGE"
		default:
			extBadge = "FILE"
		}
	}
	if len(extBadge) > 8 {
		extBadge = extBadge[:8]
	}
	safeExt := html.EscapeString(extBadge)
	safeSize := html.EscapeString(d.FormattedSize)
	safeMime := html.EscapeString(d.MimeType)
	safeEngine := html.EscapeString(d.EngineTier)
	safeStream := html.EscapeString(d.StreamURL)
	safeDL := html.EscapeString(d.DownloadURL)
	safeVType := html.EscapeString(d.VideoSourceType)

	ogType := "website"
	var mediaBlock, mediaTypeIcon, theaterBtn string
	switch {
	case d.IsVideo:
		ogType = "video.other"
		mediaTypeIcon = iconBadgeVideoSVG
		theaterBtn = `<button type="button" class="icon-btn" id="theaterBtn" title="Toggle theater width">` + iconTheaterSVG + `<span>Theater</span></button>`
		mediaBlock = `<div class="player-shell"><div class="player-wrap"><video id="player" controls playsinline preload="metadata"><source id="playerSource" src="` +
			safeStream + `" type="` + safeVType + `">Your browser cannot play this video inline.</video></div>` +
			`<div class="player-bar"><div class="quick-controls">` +
			`<button type="button" class="mini-btn" id="seekBackBtn" title="Rewind 10 seconds">` + iconSeekBackSVG + `<span>-10s</span></button>` +
			`<button type="button" class="mini-btn" id="seekFwdBtn" title="Forward 10 seconds">` + iconSeekFwdSVG + `<span>+10s</span></button>` +
			`<button type="button" class="mini-btn" id="speedBtn" title="Cycle playback speed">` + iconSpeedSVG + `<span>1&times;</span></button>` +
			`<button type="button" class="mini-btn hidden" id="pipBtn" title="Picture-in-Picture">` + iconPipSVG + `<span>PiP</span></button>` +
			`</div><div class="shortcuts"><span><kbd>Space</kbd> Play</span><span><kbd>&larr;</kbd><kbd>&rarr;</kbd> 10s</span><span><kbd>F</kbd> Full</span><span><kbd>M</kbd> Mute</span></div></div></div>` +
			`<div class="codec-note" id="codecNote">` + iconWarnSVG + `<div><b>Playback Tip:</b> MKV, HEVC, or AC3/EAC3 audio tracks can play muted or fail in web browsers. Tap <b>VLC</b>, <b>MX Player</b>, <b>PotPlayer</b>, or <b>Playlist .m3u</b> below for hardware decoding.</div></div>`
	case d.IsAudio:
		mediaTypeIcon = iconBadgeAudioSVG
		mediaBlock = `<div class="audio-wrap" id="audioCard"><div class="audio-hero"><div class="audio-disc">` + iconDiscSVG + `</div><div class="audio-meta"><div class="audio-tag">High-Bitrate Direct Audio</div><div class="audio-name">` + safeFile + `</div></div></div><audio id="player" controls preload="metadata"><source id="playerSource" src="` +
			safeStream + `" type="` + safeMime + `"></audio></div>`
	case d.IsImage:
		mediaTypeIcon = iconBadgeImageSVG
		mediaBlock = `<div class="image-wrap"><img src="` + safeStream + `" alt="` + safeFile + `" loading="eager"></div>`
	default:
		mediaTypeIcon = iconBadgeFileSVG
		mediaBlock = `<div class="file-box"><div class="file-box-emblem">` + safeExt + `</div><div class="file-box-title">Ready for Multi-Thread Download</div><div class="file-box-sub">Full HTTP Range &amp; multi-connection resume active for FDM, 1DM, IDM, Aria2, and browsers.</div></div>`
	}

	m3uBtn := ""
	extPlayers := ""
	deckClass := "bento-deck bento-single"
	if d.IsVideo || d.IsAudio {
		m3uBtn = `<button type="button" class="btn" id="m3uBtn">` + iconPlaylistSVG + `<span>Playlist .m3u</span></button>`
		extPlayers = externalPlayersSectionHTML
		deckClass = "bento-deck"
	}

	jsStream, _ := json.Marshal(d.StreamURL)
	jsDL, _ := json.Marshal(d.DownloadURL)
	jsFile, _ := json.Marshal(d.FileName)

	replacer := strings.NewReplacer(
		"__BRAND__", safeBrand,
		"__FILENAME__", safeFile,
		"__EXT__", safeExt,
		"__SIZE__", safeSize,
		"__MIME__", safeMime,
		"__ENGINE__", safeEngine,
		"__OG_TYPE__", ogType,
		"__STREAM_URL__", safeStream,
		"__DOWNLOAD_URL__", safeDL,
		"__MEDIA_ICON__", mediaTypeIcon,
		"__THEATER_BTN__", theaterBtn,
		"__MEDIA_BLOCK__", mediaBlock,
		"__DECK_CLASS__", deckClass,
		"__M3U_BTN__", m3uBtn,
		"__EXTERNAL_PLAYERS__", extPlayers,
		"__JS_STREAM_URL__", string(jsStream),
		"__JS_DOWNLOAD_URL__", string(jsDL),
		"__JS_FILENAME__", string(jsFile),
	)
	return replacer.Replace(watchTemplateHTML)
}

const (
	iconBadgeVideoSVG = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="4" width="20" height="16" rx="3.5"/><path d="M10 9l5.5 3-5.5 3V9z" fill="currentColor" stroke="none"/></svg>`
	iconBadgeAudioSVG = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/></svg>`
	iconBadgeImageSVG = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="18" height="18" rx="3.5"/><circle cx="8.5" cy="8.5" r="1.5"/><path d="M21 15l-5-5L5 21"/></svg>`
	iconBadgeFileSVG  = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/></svg>`
	iconTheaterSVG    = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="5" width="20" height="14" rx="2.5"/><path d="M6 9h12v6H6z"/></svg>`
	iconSeekBackSVG   = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/></svg>`
	iconSeekFwdSVG    = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-3-6.7L21 8"/><path d="M21 3v5h-5"/></svg>`
	iconSpeedSVG      = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 14l4-4"/><path d="M3.34 19a10 10 0 1 1 17.32 0"/></svg>`
	iconPipSVG        = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="4" width="20" height="16" rx="2.5"/><rect x="11" y="11" width="9" height="6" rx="1.2" fill="currentColor" stroke="none"/></svg>`
	iconWarnSVG       = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"/><line x1="12" y1="9" x2="12" y2="13"/><line x1="12" y1="17" x2="12.01" y2="17"/></svg>`
	iconDiscSVG       = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="2.6" fill="currentColor"/><path d="M12 3a9 9 0 0 1 9 9" stroke-linecap="round"/></svg>`
	iconPlaylistSVG   = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15V6"/><path d="M18.5 18a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5z"/><path d="M12 12H3"/><path d="M16 6H3"/><path d="M12 18H3"/></svg>`
)

const externalPlayersSectionHTML = `<section class="deck-card ext-panel">
      <div class="deck-head">
        <h2 class="deck-title">Open in External Player</h2>
        <span class="deck-sub">Hardware decode for MKV / HEVC</span>
      </div>
      <div class="player-grid">
        <button type="button" class="p-btn" data-player="vlc-android">
          <span class="p-ico"><svg viewBox="0 0 24 24" fill="none"><path d="M12 3L6.5 19h11L12 3z" fill="#fb923c"/><path d="M8.7 12.5h6.6l.8 2.4H7.9l.8-2.4z" fill="#fff7ed"/><rect x="4" y="19" width="16" height="2.4" rx="1.2" fill="#ea580c"/></svg></span>
          <span class="p-meta"><strong>VLC Player</strong><small>Android App</small></span>
        </button>
        <button type="button" class="p-btn" data-player="vlc">
          <span class="p-ico"><svg viewBox="0 0 24 24" fill="none"><path d="M12 3L6.5 19h11L12 3z" fill="#f97316"/><path d="M8.7 12.5h6.6l.8 2.4H7.9l.8-2.4z" fill="#fff7ed"/><rect x="4" y="19" width="16" height="2.4" rx="1.2" fill="#c2410c"/></svg></span>
          <span class="p-meta"><strong>VLC Media</strong><small>PC / Mac / iOS</small></span>
        </button>
        <button type="button" class="p-btn" data-player="mx">
          <span class="p-ico"><svg viewBox="0 0 24 24" fill="none"><circle cx="12" cy="12" r="9" fill="#38bdf8"/><path d="M10 8.5l6 3.5-6 3.5V8.5z" fill="#082f49"/></svg></span>
          <span class="p-meta"><strong>MX Player</strong><small>Android</small></span>
        </button>
        <button type="button" class="p-btn" data-player="mxpro">
          <span class="p-ico"><svg viewBox="0 0 24 24" fill="none"><circle cx="12" cy="12" r="9" fill="#d4af37"/><path d="M10 8.5l6 3.5-6 3.5V8.5z" fill="#141006"/></svg></span>
          <span class="p-meta"><strong>MX Player Pro</strong><small>Android Pro</small></span>
        </button>
        <button type="button" class="p-btn" data-player="potplayer">
          <span class="p-ico"><svg viewBox="0 0 24 24" fill="none"><rect x="3" y="4" width="18" height="16" rx="4" fill="#facc15"/><path d="M10 8.5l6 3.5-6 3.5V8.5z" fill="#422006"/></svg></span>
          <span class="p-meta"><strong>PotPlayer</strong><small>Windows PC</small></span>
        </button>
        <button type="button" class="p-btn" data-player="nplayer">
          <span class="p-ico"><svg viewBox="0 0 24 24" fill="none"><rect x="3" y="4" width="18" height="16" rx="4" fill="#a855f7"/><path d="M9.5 8.5l6.5 3.5-6.5 3.5V8.5z" fill="#faf5ff"/></svg></span>
          <span class="p-meta"><strong>nPlayer</strong><small>iOS / Mobile</small></span>
        </button>
        <button type="button" class="p-btn" data-player="km">
          <span class="p-ico"><svg viewBox="0 0 24 24" fill="none"><circle cx="12" cy="12" r="9" fill="#14b8a6"/><path d="M10 8.5l6 3.5-6 3.5V8.5z" fill="#042f2e"/></svg></span>
          <span class="p-meta"><strong>KMPlayer</strong><small>Android / iOS</small></span>
        </button>
        <button type="button" class="p-btn" data-player="splayer">
          <span class="p-ico"><svg viewBox="0 0 24 24" fill="none"><rect x="3" y="4" width="18" height="16" rx="4" fill="#0ea5e9"/><path d="M10 8.5l6 3.5-6 3.5V8.5z" fill="#f0f9ff"/></svg></span>
          <span class="p-meta"><strong>S Player</strong><small>Android App</small></span>
        </button>
      </div>
    </section>`
