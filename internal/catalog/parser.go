package catalog

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// ParsedMedia holds normalized movie/series metadata and release-quality scoring
// extracted from a Telegram filename, caption, and video dimensions/duration.
type ParsedMedia struct {
	CanonicalKey   string
	FallbackKey    string
	MediaType      string // "movie" or "series"
	Title          string
	NormalizedName string
	Year           int
	Season         int
	Episode        int
	Resolution     string // "2160p", "1080p", "720p", "480p", "other"
	QualityLabel   string
	QualityScore   int
	IsSample       bool
}

var (
	reSeasonEpisode = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])s(\d{1,2})\s*[.\-_ ]?(?:e|ep)(\d{1,3})(?:v\d+)?(?:$|[\s._\-\]\)])`)
	reSeasonEpWord  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])season[\s._\-]*(\d{1,2})[\s._\-]*(?:episode|ep)[\s._\-]*(\d{1,3})(?:$|[\s._\-\]\)])`)
	reSeasonOnly    = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])season[\s._\-]*(\d{1,2})(?:$|[\s._\-\]\)])`)
	reNxM           = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(\d{1,2})x(\d{1,3})(?:$|[\s._\-\]\)])`)
	reEpisodeWord   = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(?:episode|ep)[\s._\-]*(\d{1,3})(?:$|[\s._\-\]\)])`)
	reAnimeDashEp   = regexp.MustCompile(`(?i)\s+-\s+(\d{1,3})(?:v\d+)?(?:\s*[\[\(]|\s+\d{3,4}p|\s*$)`)
	reYearParen     = regexp.MustCompile(`[\[\(](19[2-9]\d|20[0-3]\d)[\]\)]`)
	reResolution    = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(2160p|4k|uhd|1080p|fhd|720p|480p|360p)(?:$|[\s._\-\]\)])`)
	reBracketTag    = regexp.MustCompile(`\[([^\[\]]*)\]`)
	reParenTag      = regexp.MustCompile(`\(([^\(\)]*)\)`)
	reHandleOrURL   = regexp.MustCompile(`(?i)(?:@[a-z0-9_]{3,}|https?://\S+|www\.\S+)`)
	reReleaseGroup  = regexp.MustCompile(`(?i)-[a-z0-9.]{2,16}$`)
	reMultiSpace    = regexp.MustCompile(`\s+`)

	reTechSplit = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(2160p|1080p|720p|480p|360p|4k|uhd|remux|bluray|blu-ray|bdrip|brrip|web-?dl|web-?rip|hdrip|dvdrip|hdtv|hdcam|camrip|cam|ts|telesync|x265|h\.?265|hevc|x264|h\.?264|av1|10bit|8bit|hdr10\+?|hdr|dolby|dv|atmos|ddp?5\.?1|dd\+|aac\d*\.?\d*|eac3|ac3|dts(?:-hd)?|dual[\s._-]*audio|multi[\s._-]*audio|esub|hc|proper|repack|extended|unrated|directors[\s._-]*cut|imax)(?:$|[\s._\-\]\)])`)
	reSampleWord = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(sample|trailer|teaser|promo|preview)(?:$|[\s._\-\]\)])`)
)

// IsVideoMedia reports whether mimeType or fileName identifies a playable video asset
// suitable for streaming in the AuroraFlix catalog (excluding photos/zips/apks).
func IsVideoMedia(mimeType, fileName string) bool {
	mimeLower := strings.ToLower(strings.TrimSpace(mimeType))
	if strings.HasPrefix(mimeLower, "video/") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(fileName)))
	switch ext {
	case ".mp4", ".mkv", ".m4v", ".mov", ".webm", ".avi", ".ts", ".flv", ".wmv", ".mpg", ".mpeg":
		return true
	default:
		return false
	}
}

// IsSubtitleMedia reports whether fileName has a sidecar subtitle extension supported by ExoPlayer.
func IsSubtitleMedia(fileName string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(fileName)))
	switch ext {
	case ".srt", ".vtt", ".ass", ".ssa":
		return true
	default:
		return false
	}
}

var subtitleLangAliases = map[string]string{
	"en": "en", "eng": "en", "english": "en",
	"hi": "hi", "hin": "hi", "hindi": "hi",
	"ml": "ml", "mal": "ml", "malayalam": "ml",
	"ta": "ta", "tam": "ta", "tamil": "ta",
	"te": "te", "tel": "te", "telugu": "te",
	"kn": "kn", "kan": "kn", "kannada": "kn",
	"es": "es", "spa": "es", "spanish": "es",
	"fr": "fr", "fre": "fr", "fra": "fr", "french": "fr",
	"de": "de", "ger": "de", "deu": "de", "german": "de",
	"ar": "ar", "ara": "ar", "arabic": "ar",
	"ja": "ja", "jpn": "ja", "japanese": "ja",
	"ko": "ko", "kor": "ko", "korean": "ko",
}

// ExtractSubtitleMeta parses subtitle language, optional SxxEyy numbers, and normalized title from fileName.
func ExtractSubtitleMeta(fileName string) (lang string, season, episode int, normTitle string) {
	lang = "und"
	trimmed := strings.TrimSpace(fileName)
	ext := filepath.Ext(trimmed)
	base := strings.TrimSuffix(trimmed, ext)

	if parts := strings.FieldsFunc(base, func(r rune) bool {
		return r == '.' || r == '_' || r == '-' || r == ' ' || r == '[' || r == ']' || r == '(' || r == ')'
	}); len(parts) > 1 {
		last := strings.ToLower(parts[len(parts)-1])
		if mapped, ok := subtitleLangAliases[last]; ok {
			lang = mapped
			if idx := strings.LastIndexAny(base, "._- [("); idx > 0 {
				base = base[:idx]
			}
		}
	}

	parsed := ParseMedia(base+".mkv", "", 0, 0, 0)
	return lang, parsed.Season, parsed.Episode, parsed.NormalizedName
}

// ParseMedia inspects fileName, optional caption, and video dimensions/duration to produce
// normalized title identity, episode numbers, resolution, and deterministic quality score.
func ParseMedia(fileName, caption string, width, height, durationSec int) ParsedMedia {
	rawBase := stripVideoExt(strings.TrimSpace(fileName))
	combined := strings.TrimSpace(rawBase + " " + strings.ReplaceAll(caption, "\n", " "))

	mediaType := "movie"
	season := 0
	episode := 0
	cutIdx := len(rawBase)

	if loc := reSeasonEpisode.FindStringSubmatchIndex(rawBase); len(loc) >= 6 {
		s, _ := strconv.Atoi(rawBase[loc[2]:loc[3]])
		e, _ := strconv.Atoi(rawBase[loc[4]:loc[5]])
		if s > 0 && e > 0 {
			season, episode = s, e
			mediaType = "series"
			if loc[0] < cutIdx {
				cutIdx = loc[0]
			}
		}
	} else if loc := reSeasonEpWord.FindStringSubmatchIndex(rawBase); len(loc) >= 6 {
		s, _ := strconv.Atoi(rawBase[loc[2]:loc[3]])
		e, _ := strconv.Atoi(rawBase[loc[4]:loc[5]])
		if s > 0 && e > 0 {
			season, episode = s, e
			mediaType = "series"
			if loc[0] < cutIdx {
				cutIdx = loc[0]
			}
		}
	} else if loc := reNxM.FindStringSubmatchIndex(rawBase); len(loc) >= 6 {
		s, _ := strconv.Atoi(rawBase[loc[2]:loc[3]])
		e, _ := strconv.Atoi(rawBase[loc[4]:loc[5]])
		if s > 0 && e > 0 {
			season, episode = s, e
			mediaType = "series"
			if loc[0] < cutIdx {
				cutIdx = loc[0]
			}
		}
	} else if loc := reEpisodeWord.FindStringSubmatchIndex(rawBase); len(loc) >= 4 {
		e, _ := strconv.Atoi(rawBase[loc[2]:loc[3]])
		if e > 0 {
			season, episode = 1, e
			mediaType = "series"
			if loc[0] < cutIdx {
				cutIdx = loc[0]
			}
		}
	} else if loc := reAnimeDashEp.FindStringSubmatchIndex(rawBase); len(loc) >= 4 {
		e, _ := strconv.Atoi(rawBase[loc[2]:loc[3]])
		if e > 0 && e <= 500 {
			season, episode = 1, e
			mediaType = "series"
			if loc[0] < cutIdx {
				cutIdx = loc[0]
			}
		}
	}

	// If filename only specified an episode number, allow caption or earlier filename text to supply "Season N".
	if mediaType == "series" && season == 1 {
		if m := reSeasonOnly.FindStringSubmatch(caption + " " + rawBase); len(m) == 2 {
			if s, err := strconv.Atoi(m[1]); err == nil && s > 0 {
				season = s
			}
		}
	}

	// Fallback: check caption for SxxEyy / Season X Episode Y when filename omits it (e.g. generic Telegram video name).
	if mediaType == "movie" && caption != "" {
		if m := reSeasonEpisode.FindStringSubmatch(caption); len(m) == 3 {
			s, _ := strconv.Atoi(m[1])
			e, _ := strconv.Atoi(m[2])
			if s > 0 && e > 0 {
				season, episode = s, e
				mediaType = "series"
			}
		} else if m := reSeasonEpWord.FindStringSubmatch(caption); len(m) == 3 {
			s, _ := strconv.Atoi(m[1])
			e, _ := strconv.Atoi(m[2])
			if s > 0 && e > 0 {
				season, episode = s, e
				mediaType = "series"
			}
		}
	}

	// Detect resolution from filename/caption first, then fall back to actual video dimensions.
	res := detectResolution(combined, width, height)

	// Determine release source / codec / HDR tags and score.
	sourceLabel, sourceScore := detectSource(combined)
	codecLabel, codecScore := detectCodec(combined)
	hdrBonus := detectHDRAndAudioBonus(combined)

	isSample := reSampleWord.MatchString(combined)
	if !isSample && mediaType == "movie" && durationSec > 0 && durationSec < 360 {
		isSample = true
	}

	score := resolutionBaseScore(res) + sourceScore + codecScore + hdrBonus
	if isSample {
		score -= 100000
	}

	qualityLabel := buildQualityLabel(res, sourceLabel, codecLabel, isSample)

	// Extract title + release year from the prefix before SxxEyy / technical tags.
	titleSource := rawBase
	if cutIdx > 0 && cutIdx < len(titleSource) {
		titleSource = titleSource[:cutIdx]
	}
	if looksGenericFilename(titleSource) && strings.TrimSpace(caption) != "" {
		firstLine := strings.Split(strings.TrimSpace(caption), "\n")[0]
		titleSource = firstLine
	}

	cleanTitle, year := extractTitleAndYear(titleSource)
	if cleanTitle == "" {
		cleanTitle = "Untitled"
	}
	norm := NormalizeTitle(cleanTitle)
	if norm == "" {
		norm = "untitled"
	}

	fallbackKey := fmt.Sprintf("title:%s:%s:%d", mediaType, norm, year)
	if mediaType == "series" {
		fallbackKey = fmt.Sprintf("title:series:%s:0", norm)
	}

	return ParsedMedia{
		CanonicalKey:   fallbackKey,
		FallbackKey:    fallbackKey,
		MediaType:      mediaType,
		Title:          cleanTitle,
		NormalizedName: norm,
		Year:           year,
		Season:         season,
		Episode:        episode,
		Resolution:     res,
		QualityLabel:   qualityLabel,
		QualityScore:   score,
		IsSample:       isSample,
	}
}

// NormalizeTitle lowercases and strips punctuation so minor punctuation or separator differences
// collapse to identical canonical movie keys.
func NormalizeTitle(title string) string {
	cleaned := strings.NewReplacer("'", "", "’", "", "`", "").Replace(strings.ToLower(title))
	var b strings.Builder
	b.Grow(len(cleaned))
	prevSpace := false
	for _, r := range cleaned {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace && b.Len() > 0 {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func stripVideoExt(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".mp4", ".mkv", ".m4v", ".mov", ".webm", ".avi", ".ts", ".flv", ".wmv", ".mpg", ".mpeg", ".srt", ".vtt", ".ass", ".ssa":
		return strings.TrimSuffix(name, filepath.Ext(name))
	default:
		return name
	}
}

func looksGenericFilename(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "" {
		return true
	}
	prefixes := []string{"video_", "file_", "doc_", "tg_", "vid_", "document_"}
	for _, p := range prefixes {
		if strings.HasPrefix(low, p) {
			return true
		}
	}
	return false
}

func extractTitleAndYear(raw string) (string, int) {
	cleaned := reHandleOrURL.ReplaceAllString(raw, " ")

	// Remove bracketed/paren metadata tags EXCEPT a parenthesized release year like (2008).
	year := 0
	if m := reYearParen.FindStringSubmatch(cleaned); len(m) == 2 {
		if y, err := strconv.Atoi(m[1]); err == nil {
			year = y
		}
	}

	cleaned = reBracketTag.ReplaceAllString(cleaned, " ")
	cleaned = reParenTag.ReplaceAllStringFunc(cleaned, func(tok string) string {
		if reYearParen.MatchString(tok) {
			return " " + strings.Trim(tok, "()[] ") + " "
		}
		return " "
	})

	// Remove trailing release-group suffix only if attached after tech tags or dash.
	if loc := reTechSplit.FindStringIndex(cleaned); len(loc) > 0 && loc[0] > 0 {
		cleaned = cleaned[:loc[0]]
	} else {
		cleaned = reReleaseGroup.ReplaceAllString(cleaned, "")
	}

	// Replace dots/underscores with spaces and normalize whitespace.
	cleaned = strings.NewReplacer(".", " ", "_", " ").Replace(cleaned)
	cleaned = reMultiSpace.ReplaceAllString(strings.TrimSpace(cleaned), " ")
	cleaned = strings.Trim(cleaned, " -:|")

	tokens := strings.Fields(cleaned)
	if len(tokens) == 0 {
		return "", year
	}

	// Find standalone year token from right to left so "2012 2009" picks 2009 and leaves "2012" as title.
	yearIdx := -1
	for i := len(tokens) - 1; i >= 1; i-- {
		if isPlausibleYear(tokens[i]) {
			y, _ := strconv.Atoi(tokens[i])
			year = y
			yearIdx = i
			break
		}
	}
	if yearIdx > 0 {
		tokens = tokens[:yearIdx]
	} else if year > 0 && len(tokens) > 1 && tokens[len(tokens)-1] == strconv.Itoa(year) {
		tokens = tokens[:len(tokens)-1]
	}

	title := strings.Trim(strings.Join(tokens, " "), " -:|")
	return smartTitleCase(title), year
}

func isPlausibleYear(tok string) bool {
	if len(tok) != 4 {
		return false
	}
	y, err := strconv.Atoi(tok)
	return err == nil && y >= 1920 && y <= 2032
}

func smartTitleCase(s string) string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return ""
	}
	smallWords := map[string]bool{
		"a": true, "an": true, "and": true, "as": true, "at": true,
		"but": true, "by": true, "for": true, "in": true, "of": true,
		"on": true, "or": true, "the": true, "to": true, "vs": true,
	}
	for i, w := range words {
		low := strings.ToLower(w)
		if i > 0 && i < len(words)-1 && smallWords[low] {
			words[i] = low
			continue
		}
		if w == strings.ToUpper(w) && len(w) <= 4 && hasLetter(w) {
			// Keep acronyms/roman numerals like II, III, FBI, USA intact.
			continue
		}
		runes := []rune(low)
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
		}
		words[i] = string(runes)
	}
	return strings.Join(words, " ")
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func detectResolution(text string, width, height int) string {
	if m := reResolution.FindStringSubmatch(text); len(m) == 2 {
		switch strings.ToLower(m[1]) {
		case "2160p", "4k", "uhd":
			return "2160p"
		case "1080p", "fhd":
			return "1080p"
		case "720p":
			return "720p"
		case "480p", "360p":
			return "480p"
		}
	}
	maxDim := max(width, height)
	switch {
	case maxDim >= 3200:
		return "2160p"
	case maxDim >= 1600 || height >= 900:
		return "1080p"
	case maxDim >= 1100 || height >= 650:
		return "720p"
	case maxDim > 0:
		return "480p"
	default:
		return "other"
	}
}

func resolutionBaseScore(res string) int {
	switch res {
	case "2160p":
		return 4000
	case "1080p":
		return 3000
	case "720p":
		return 2000
	case "480p":
		return 1000
	default:
		return 500
	}
}

func detectSource(text string) (string, int) {
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "remux"):
		return "REMUX", 500
	case strings.Contains(low, "bluray") || strings.Contains(low, "blu-ray") || strings.Contains(low, "bdrip") || strings.Contains(low, "brrip"):
		return "BluRay", 400
	case strings.Contains(low, "web-dl") || strings.Contains(low, "webdl"):
		return "WEB-DL", 300
	case strings.Contains(low, "webrip") || strings.Contains(low, "web-rip"):
		return "WEBRip", 220
	case strings.Contains(low, "hdtv"):
		return "HDTV", 160
	case strings.Contains(low, "hdrip") || strings.Contains(low, "dvdrip"):
		return "HDRip", 120
	case strings.Contains(low, "hdcam") || strings.Contains(low, "camrip") || strings.Contains(low, "hdts") || regexp.MustCompile(`(?i)\b(cam|ts)\b`).MatchString(low):
		return "CAM", -300
	default:
		return "", 0
	}
}

func detectCodec(text string) (string, int) {
	low := strings.ToLower(text)
	has10Bit := strings.Contains(low, "10bit") || strings.Contains(low, "10-bit")
	switch {
	case regexp.MustCompile(`(?i)\bav1\b`).MatchString(low):
		if has10Bit {
			return "AV1 10bit", 90
		}
		return "AV1", 65
	case strings.Contains(low, "x265") || strings.Contains(low, "hevc") || strings.Contains(low, "h265") || strings.Contains(low, "h.265"):
		if has10Bit {
			return "x265 10bit", 85
		}
		return "x265", 60
	case strings.Contains(low, "x264") || strings.Contains(low, "h264") || strings.Contains(low, "h.264") || regexp.MustCompile(`(?i)\bavc\b`).MatchString(low):
		return "x264", 20
	default:
		if has10Bit {
			return "10bit", 25
		}
		return "", 0
	}
}

func detectHDRAndAudioBonus(text string) int {
	low := strings.ToLower(text)
	bonus := 0
	if strings.Contains(low, "atmos") || strings.Contains(low, "truehd") || strings.Contains(low, "dts-hd") {
		bonus += 20
	} else if strings.Contains(low, "ddp") || strings.Contains(low, "dd+") || strings.Contains(low, "eac3") || strings.Contains(low, "ac3") {
		bonus += 10
	}
	if strings.Contains(low, "dolby vision") || strings.Contains(low, "dovi") || strings.Contains(low, "hdr10") || regexp.MustCompile(`(?i)\bhdr\b`).MatchString(low) {
		bonus += 30
	}
	if strings.Contains(low, "dual audio") || strings.Contains(low, "dual-audio") || strings.Contains(low, "dual.audio") {
		bonus += 15
	}
	return bonus
}

func buildQualityLabel(res, source, codec string, isSample bool) string {
	var parts []string
	if res != "" && res != "other" {
		parts = append(parts, res)
	}
	if source != "" {
		parts = append(parts, source)
	}
	if codec != "" {
		parts = append(parts, codec)
	}
	if isSample {
		parts = append(parts, "Sample")
	}
	if len(parts) == 0 {
		return "HD"
	}
	return strings.Join(parts, " • ")
}
