package web

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"time"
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

// PublicIndexItem describes one sanitized recently indexed movie or series for the homepage feed.
type PublicIndexItem struct {
	Title        string  `json:"title"`
	MediaType    string  `json:"media_type"`
	Year         int     `json:"year,omitempty"`
	Rating       float64 `json:"rating,omitempty"`
	QualityLabel string  `json:"quality_label,omitempty"`
	PosterURL    string  `json:"poster_url,omitempty"`
	BackdropURL  string  `json:"backdrop_url,omitempty"`
	TimeAgo      string  `json:"time_ago"`
}

// HomeViewData holds sanitized values rendered into GET / on AuroraPlay.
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
	RawMovies       int64
	RawSeries       int64
	RawFiles        int64
	HealthyBots     int
	ClusterNodes    int
	Year            string
	Updates         []PublicIndexItem
}

// FormatRelativeTime returns a compact human-readable relative age like "4m ago".
func FormatRelativeTime(t, now time.Time) string {
	if t.IsZero() {
		return "live"
	}
	d := now.Sub(t)
	if d < time.Minute {
		return "just now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	days := int(d.Hours() / 24)
	if days == 1 {
		return "1d ago"
	}
	return fmt.Sprintf("%dd ago", days)
}

// RenderHomeHTML renders the smoked-glass Obsidian & Gold AuroraPlay homepage.
func RenderHomeHTML(d HomeViewData) string {
	displayBrand := strings.TrimSpace(d.BrandName)
	if displayBrand == "" || strings.EqualFold(displayBrand, "tg-dirl") {
		displayBrand = "AuroraPlay"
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

	dlAnimIcon := `<span class="dl-arrow-anim" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><g class="arrow-head"><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></g></svg></span>`
	dlSmallIcon := `<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></svg>`
	tgIcon := `<svg viewBox="0 0 24 24" fill="currentColor"><path d="M21.94 3.46a1.1 1.1 0 0 0-1.15-.16L2.46 10.67a1.08 1.08 0 0 0 .06 2.02l4.7 1.56 1.8 5.75a1.05 1.05 0 0 0 1.76.43l2.63-2.6 4.74 3.5a1.1 1.1 0 0 0 1.73-.66l2.6-16.1a1.1 1.1 0 0 0-.54-1.11zM9.2 13.73l8.67-5.58-6.98 6.64-.31 3.1-1.38-4.16z"/></svg>`

	headerDLBtn := `<a class="btn-dl-hero btn-dl-compact btn-disabled" href="#updates">Pending</a>`
	heroDLBtn := `<span class="btn-dl-hero btn-disabled">` + dlAnimIcon + `<span>APK Pending</span></span>`
	modalDLBtn := ""
	if strings.TrimSpace(d.APKDownloadURL) != "" {
		safeDL := html.EscapeString(d.APKDownloadURL)
		headerDLBtn = `<a class="btn-dl-hero btn-dl-compact" href="` + safeDL + `">` + dlSmallIcon + `<span>Download</span></a>`
		metaSpan := `<span class="btn-dl-meta">v` + safeVer + `</span>`
		if strings.TrimSpace(d.APKSizeText) != "" {
			metaSpan = `<span class="btn-dl-meta">v` + safeVer + ` &bull; ` + html.EscapeString(d.APKSizeText) + `</span>`
		}
		heroDLBtn = `<a class="btn-dl-hero" href="` + safeDL + `">` + dlAnimIcon + `<span>Download AuroraPlay APK</span>` + metaSpan + `</a>`
		modalDLBtn = `<a class="btn-dl-hero" style="justify-content:center;" href="` + safeDL + `">` + dlAnimIcon + `<span>Download AuroraPlay APK</span></a>`
	}

	guideDLBtn := `<a class="btn-glass" href="#updates">APK Pending</a>`
	if strings.TrimSpace(d.APKDownloadURL) != "" {
		safeDL := html.EscapeString(d.APKDownloadURL)
		guideDLBtn = `<a class="btn-dl-hero" style="height:44px;padding:0 18px;font-size:.88rem;" href="` + safeDL + `">` + dlSmallIcon + `<span>Download AuroraPlay App</span></a>`
	}

	heroTGBtn := `<a class="btn-glass" href="#bot-guide">` + tgIcon + `<span>Search &amp; /app in Telegram</span></a>`
	guideTGBtn := `<span class="util-chip">Send title or file to Telegram bot</span>`
	modalTGBtn := `<span class="util-chip">Send /app or title in Telegram bot</span>`
	if strings.TrimSpace(d.TelegramBotURL) != "" {
		safeTG := html.EscapeString(d.TelegramBotURL)
		label := "Open Telegram Bot"
		if strings.TrimSpace(d.BotUsername) != "" {
			label = "Open @" + html.EscapeString(d.BotUsername)
		}
		heroTGBtn = `<a class="btn-glass" href="` + safeTG + `" target="_blank" rel="noopener noreferrer">` + tgIcon + `<span>` + label + `</span></a>`
		guideTGBtn = `<a class="btn-glass" style="height:44px;padding:0 16px;font-size:.86rem;" href="` + safeTG + `" target="_blank" rel="noopener noreferrer">` + tgIcon + `<span>` + label + `</span></a>`
		modalTGBtn = `<a class="btn-glass" href="` + safeTG + `" target="_blank" rel="noopener noreferrer">` + tgIcon + `<span>` + label + `</span></a>`
	}

	apkSizeChip := ""
	if strings.TrimSpace(d.APKSizeText) != "" {
		apkSizeChip = `<span class="util-chip">Size: ` + html.EscapeString(d.APKSizeText) + `</span>`
	}
	apkSHAChip := ""
	if sha := strings.TrimSpace(d.APKSHA256); sha != "" {
		shortSHA := sha
		if len(shortSHA) > 12 {
			shortSHA = shortSHA[:12] + "..."
		}
		apkSHAChip = `<button type="button" class="util-chip" id="copyShaBtn" title="Copy full SHA-256 checksum">SHA-256: ` + html.EscapeString(shortSHA) + `</button>`
	}

	releaseNotesHTML := ""
	if notes := strings.TrimSpace(d.ReleaseNotes); notes != "" {
		releaseNotesHTML = `<div class="release-bar"><strong>v` + safeVer + ` Release:</strong> ` + html.EscapeString(notes) + `</div>`
	}

	// Pick spotlight from the newest update with backdrop/poster artwork, or newest item overall.
	spotArtHTML := ""
	spotTitle := safeBrand + " Catalog Engine"
	spotMeta := "Live multi-channel archive sync active"
	if len(d.Updates) > 0 {
		spot := d.Updates[0]
		for _, cand := range d.Updates {
			if cand.BackdropURL != "" || cand.PosterURL != "" {
				spot = cand
				break
			}
		}
		art := spot.BackdropURL
		if art == "" {
			art = spot.PosterURL
		}
		if art != "" {
			spotArtHTML = `<img class="spotlight-bg" src="` + html.EscapeString(art) + `" alt="` + html.EscapeString(spot.Title) + `" fetchpriority="high" decoding="async" width="1280" height="720">`
		}
		spotTitle = html.EscapeString(spot.Title)
		var parts []string
		if spot.MediaType == "series" {
			parts = append(parts, "TV Series")
		} else {
			parts = append(parts, "Movie")
		}
		if spot.Year > 0 {
			parts = append(parts, strconvItoa(spot.Year))
		}
		if spot.QualityLabel != "" {
			parts = append(parts, spot.QualityLabel)
		}
		if spot.TimeAgo != "" {
			parts = append(parts, "Indexed "+spot.TimeAgo)
		}
		spotMeta = html.EscapeString(strings.Join(parts, " • "))
	}

	// Render SSR initial poster cards + compact feed rows for zero-flash first paint.
	var cardsSB, rowsSB strings.Builder
	for i, item := range d.Updates {
		delay := i * 38
		if delay > 380 {
			delay = 380
		}
		typeLbl := "Movie"
		if item.MediaType == "series" {
			typeLbl = "Series"
		}
		artHTML := `<div class="poster-fallback">` + html.EscapeString(monogram2(item.Title)) + `</div>`
		if item.PosterURL != "" {
			artHTML = `<img class="poster-img" loading="lazy" decoding="async" width="342" height="513" alt="` + html.EscapeString(item.Title) + `" src="` + html.EscapeString(item.PosterURL) + `">`
		}
		qBadge := ""
		if qShort := compactQualityBadge(item.QualityLabel); qShort != "" {
			qBadge = `<span class="p-pill gold">` + html.EscapeString(qShort) + `</span>`
		}
		yrTxt := ""
		if item.Year > 0 {
			yrTxt = strconvItoa(item.Year)
		}
		fmt.Fprintf(&cardsSB,
			`<article class="poster-card" style="animation-delay:%dms">%s<div class="poster-scrim"></div><div class="poster-top"><span class="p-pill">%s</span>%s</div><div class="poster-foot"><div class="poster-title">%s</div><div class="poster-sub"><span>%s</span><span class="poster-time">%s</span></div></div></article>`,
			delay,
			artHTML,
			typeLbl,
			qBadge,
			html.EscapeString(item.Title),
			html.EscapeString(yrTxt),
			html.EscapeString(item.TimeAgo),
		)
		if i < 6 {
			dispTitle := item.Title
			if item.Year > 0 {
				dispTitle = fmt.Sprintf("%s (%d)", item.Title, item.Year)
			}
			qSpan := ""
			if item.QualityLabel != "" {
				qSpan = `<span class="feed-q">` + html.EscapeString(item.QualityLabel) + `</span>`
			}
			fmt.Fprintf(&rowsSB,
				`<div class="feed-row"><div class="feed-left"><span class="pulse-dot" style="width:6px;height:6px;flex-shrink:0;"></span><span class="feed-name">%s</span></div><div class="feed-right">%s<span>%s</span></div></div>`,
				html.EscapeString(dispTitle),
				qSpan,
				html.EscapeString(item.TimeAgo),
			)
		}
	}
	if len(d.Updates) == 0 {
		cardsSB.WriteString(`<div class="glass-panel" style="grid-column:1/-1;padding:24px;text-align:center;color:var(--muted);font-size:0.9rem;">Catalog index syncing — latest additions will appear here automatically.</div>`)
	}

	jsOrigin, _ := json.Marshal(d.ServerOrigin)
	jsSHA, _ := json.Marshal(strings.TrimSpace(d.APKSHA256))
	updatesSlice := d.Updates
	if updatesSlice == nil {
		updatesSlice = []PublicIndexItem{}
	}
	jsUpdates, _ := json.Marshal(updatesSlice)

	replacer := strings.NewReplacer(
		"__TITLE_BRAND__", safeBrand,
		"__BRAND__", safeBrand,
		"__STATUS_DOT_CLASS__", dotClass,
		"__STATUS_TEXT__", safeStatus,
		"__HEADER_DL_BTN__", headerDLBtn,
		"__HERO_DL_BTN__", heroDLBtn,
		"__HERO_TG_BTN__", heroTGBtn,
		"__GUIDE_DL_BTN__", guideDLBtn,
		"__GUIDE_TG_BTN__", guideTGBtn,
		"__MODAL_CTAS_HTML__", modalDLBtn+modalTGBtn,
		"__APP_VERSION__", safeVer,
		"__APK_SIZE_CHIP__", apkSizeChip,
		"__APK_SHA_CHIP__", apkSHAChip,
		"__SERVER_ORIGIN__", safeOrigin,
		"__RELEASE_NOTES_HTML__", releaseNotesHTML,
		"__SPOTLIGHT_ART_HTML__", spotArtHTML,
		"__SPOT_TITLE__", spotTitle,
		"__SPOT_META__", spotMeta,
		"__STAT_MOVIES__", movies,
		"__STAT_SERIES__", series,
		"__STAT_FILES__", files,
		"__RAW_MOVIES__", fmt.Sprintf("%d", d.RawMovies),
		"__RAW_SERIES__", fmt.Sprintf("%d", d.RawSeries),
		"__RAW_FILES__", fmt.Sprintf("%d", d.RawFiles),
		"__STAT_BOTS__", strconvItoa(bots),
		"__STAT_NODES__", strconvItoa(nodes),
		"__INITIAL_UPDATES_CARDS__", cardsSB.String(),
		"__INITIAL_FEED_ROWS__", rowsSB.String(),
		"__YEAR__", year,
		"__JS_SERVER_ORIGIN__", string(jsOrigin),
		"__JS_APK_SHA256__", string(jsSHA),
		"__JS_INITIAL_UPDATES__", string(jsUpdates),
	)
	return replacer.Replace(homeTemplateHTML)
}

func compactQualityBadge(label string) string {
	up := strings.ToUpper(strings.TrimSpace(label))
	if up == "" {
		return ""
	}
	switch {
	case strings.Contains(up, "2160"), strings.Contains(up, "4K"):
		return "4K"
	case strings.Contains(up, "1080"):
		return "1080p"
	case strings.Contains(up, "720"):
		return "720p"
	case strings.Contains(up, "480"):
		return "480p"
	default:
		if idx := strings.Index(label, "•"); idx > 0 {
			return strings.TrimSpace(label[:idx])
		}
		return strings.TrimSpace(label)
	}
}

func monogram2(title string) string {
	t := strings.TrimSpace(title)
	if t == "" {
		return "AF"
	}
	runes := []rune(strings.ToUpper(t))
	if len(runes) >= 2 {
		return string(runes[:2])
	}
	return string(runes)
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
	BrandName        string
	FileName         string
	FileExt          string
	FormattedSize    string
	MimeType         string
	EngineTier       string
	StreamURL        string
	PrimaryStreamURL string
	PreconnectOrigin string
	StreamMirrors    []string
	DownloadURL      string
	APKDownloadURL  string
	AppVersion      string
	TelegramBotURL  string
	BotUsername     string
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
	primaryStream := strings.TrimSpace(d.PrimaryStreamURL)
	if primaryStream == "" {
		primaryStream = d.StreamURL
	}
	safePrimaryStream := html.EscapeString(primaryStream)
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
			safePrimaryStream + `" type="` + safeVType + `">Your browser cannot play this video inline.</video></div>` +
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
			safePrimaryStream + `" type="` + safeMime + `"></audio></div>`
	case d.IsImage:
		mediaTypeIcon = iconBadgeImageSVG
		mediaBlock = `<div class="image-wrap"><img src="` + safePrimaryStream + `" alt="` + safeFile + `" loading="eager"></div>`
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
	mirrors := d.StreamMirrors
	if len(mirrors) == 0 {
		mirrors = []string{primaryStream}
	}
	jsMirrors, _ := json.Marshal(mirrors)
	jsDL, _ := json.Marshal(d.DownloadURL)
	jsFile, _ := json.Marshal(d.FileName)

	preconnectTag := ""
	if origin := strings.TrimSpace(d.PreconnectOrigin); strings.HasPrefix(origin, "https://") || strings.HasPrefix(origin, "http://") {
		preconnectTag = "\n  <link rel=\"preconnect\" href=\"" + html.EscapeString(origin) + "\" crossorigin>"
	}

	var appCTAs []string
	if strings.TrimSpace(d.APKDownloadURL) != "" {
		lbl := "Download AuroraPlay App"
		if ver := strings.TrimSpace(d.AppVersion); ver != "" {
			lbl += " (v" + html.EscapeString(ver) + ")"
		}
		appCTAs = append(appCTAs, `<a class="btn btn-gold" href="`+html.EscapeString(d.APKDownloadURL)+`">`+lbl+`</a>`)
	}
	if strings.TrimSpace(d.TelegramBotURL) != "" {
		botLbl := "Open Telegram Bot"
		if strings.TrimSpace(d.BotUsername) != "" {
			botLbl = "Search &amp; Upload via @" + html.EscapeString(d.BotUsername)
		}
		appCTAs = append(appCTAs, `<a class="btn" href="`+html.EscapeString(d.TelegramBotURL)+`" target="_blank" rel="noopener noreferrer">`+botLbl+`</a>`)
	}
	appPromoHTML := `<section class="deck-card app-promo"><div><div class="app-promo-kicker">AuroraPlay App &amp; Telegram Bot Sync</div><div class="app-promo-sub">Type any movie name in our Telegram Bot for instant Watch &amp; Download links — or send any movie/series file to the bot and it will automatically be added to the AuroraPlay App.</div></div>`
	if len(appCTAs) > 0 {
		appPromoHTML += `<div class="app-promo-actions">` + strings.Join(appCTAs, "") + `</div>`
	}
	appPromoHTML += `</section>`

	replacer := strings.NewReplacer(
		"__BRAND__", safeBrand,
		"__FILENAME__", safeFile,
		"__EXT__", safeExt,
		"__SIZE__", safeSize,
		"__MIME__", safeMime,
		"__ENGINE__", safeEngine,
		"__OG_TYPE__", ogType,
		"__PRECONNECT_LINK__", preconnectTag,
		"__STREAM_URL__", safeStream,
		"__DOWNLOAD_URL__", safeDL,
		"__MEDIA_ICON__", mediaTypeIcon,
		"__THEATER_BTN__", theaterBtn,
		"__MEDIA_BLOCK__", mediaBlock,
		"__DECK_CLASS__", deckClass,
		"__M3U_BTN__", m3uBtn,
		"__EXTERNAL_PLAYERS__", extPlayers,
		"__APP_PROMO_CARD__", appPromoHTML,
		"__JS_STREAM_URL__", string(jsStream),
		"__JS_STREAM_MIRRORS__", string(jsMirrors),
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
