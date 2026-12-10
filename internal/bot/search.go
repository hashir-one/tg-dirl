package bot

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gotd/td/telegram/message"
	"github.com/gotd/td/telegram/message/markup"
	"github.com/gotd/td/telegram/message/styling"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"

	"tg-dirl/internal/db"
	tginternal "tg-dirl/internal/tg"
)

const (
	callbackCatalogPrefix = "cat:t:"
	maxCallbackBytes      = 64
)

var reTrailingSearchYear = regexp.MustCompile(`^(.*?)(?:\s*[\(\[]?\s*((?:19|20)\d{2})\s*[\)\]]?)$`)

// CatalogSearcher queries indexed movies/series so the Telegram bot can reply with
// direct Watch Online and Download links when users search by title.
type CatalogSearcher interface {
	Search(ctx context.Context, q, mediaType, genre, userKey string, limit, offset int) ([]db.CatalogTitle, int, error)
	Detail(ctx context.Context, titleID int64, userKey string) (*db.CatalogTitleDetail, error)
}

func (h *Handler) handleSearchCommand(ctx context.Context, senderID int64, text string, e tg.Entities, u *tg.UpdateNewMessage) error {
	query := stripCommandArg(text)
	if len([]rune(query)) < 2 {
		return h.replySearchHelp(ctx, e, u)
	}
	return h.executeCatalogSearch(ctx, senderID, query, e, u)
}

func (h *Handler) handlePlainTextMessage(ctx context.Context, senderID int64, text string, e tg.Entities, u *tg.UpdateNewMessage) error {
	query := strings.TrimSpace(text)
	if h.searcher == nil || len([]rune(query)) < 2 {
		return h.replyOnboardingHelp(ctx, e, u)
	}
	return h.executeCatalogSearch(ctx, senderID, query, e, u)
}

func (h *Handler) replySearchHelp(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
	kb := h.appActionKeyboard()
	_, err := h.replySender(e, u).NoWebpage().Markup(kb).StyledText(ctx,
		styling.Bold("🔍 Search Movies & Series"),
		styling.Plain("\n\nType any movie or series name (or send "),
		styling.Code("/search Dune"),
		styling.Plain(") and I'll reply with instant Download & Watch Online links.\n\n📤 "),
		styling.Bold("Auto-Add to App: "),
		styling.Plain("Send or forward any movie/series file here — your links generate instantly and new titles are automatically added to the AuroraFlix App."),
	)
	return err
}

func (h *Handler) replyOnboardingHelp(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
	kb := h.appActionKeyboard()
	_, err := h.replySender(e, u).NoWebpage().Markup(kb).StyledText(ctx,
		styling.Bold("⚡ Search or Send Media"),
		styling.Plain("\n\n• "),
		styling.Bold("Find a Movie: "),
		styling.Plain("Type any title (e.g. "),
		styling.Code("Iron Man"),
		styling.Plain(" or "),
		styling.Code("/search Dune"),
		styling.Plain(") to get direct Download & Watch Online links.\n• "),
		styling.Bold("Add & Stream File: "),
		styling.Plain("Send or forward any file, video, or audio (up to "),
		styling.Bold("4 GB"),
		styling.Plain(") — links generate immediately and video titles are "),
		styling.Bold("automatically added to the AuroraFlix App"),
		styling.Plain("."),
	)
	return err
}

func (h *Handler) executeCatalogSearch(ctx context.Context, senderID int64, rawQuery string, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.allowRate(senderID) {
		_, _ = h.replySender(e, u).Text(ctx, "⏳ Too many requests. Please wait a few seconds before searching again.")
		return nil
	}
	if h.searcher == nil {
		return h.replyOnboardingHelp(ctx, e, u)
	}

	items, err := h.searchCatalogSmart(ctx, rawQuery)
	if err != nil {
		h.log.Warn("Catalog DB search failed", zap.String("query", rawQuery), zap.Error(err))
		_, rErr := h.replySender(e, u).Text(ctx, "❌ Search temporarily unavailable. Please try again shortly.")
		return rErr
	}
	if len(items) == 0 {
		textOpts, kb := h.buildCatalogMissReply(rawQuery)
		_, rErr := h.replySender(e, u).NoWebpage().Markup(kb).StyledText(ctx, textOpts...)
		return rErr
	}

	detail, err := h.searcher.Detail(ctx, items[0].ID, "")
	if err != nil || detail == nil {
		// Fallback gracefully using summary hit metadata if Detail returned nil/transient error.
		detail = &db.CatalogTitleDetail{Title: items[0]}
	}

	textOpts, kb, err := h.buildCatalogHitReply(senderID, detail, items, 0)
	if err != nil {
		textOpts, kb = h.buildCatalogMissReply(rawQuery)
		_, rErr := h.replySender(e, u).NoWebpage().Markup(kb).StyledText(ctx, textOpts...)
		return rErr
	}

	builder := h.replySender(e, u).NoWebpage()
	if kb != nil {
		builder = builder.Markup(kb)
	}
	_, err = builder.StyledText(ctx, textOpts...)
	return err
}

func (h *Handler) handleCatalogCallback(ctx context.Context, senderID int64, dataStr string, e tg.Entities, u *tg.UpdateBotCallbackQuery) error {
	titleID, fileIdx, siblingIDs, ok := parseCatalogCallback(dataStr)
	if !ok || h.searcher == nil {
		h.answerCallback(ctx, u.QueryID, "Search expired. Send the title name again.")
		return nil
	}
	if !h.allowRate(senderID) {
		h.answerCallback(ctx, u.QueryID, "⏳ Please wait a few seconds.")
		return nil
	}

	detail, err := h.searcher.Detail(ctx, titleID, "")
	if err != nil || detail == nil {
		h.answerCallback(ctx, u.QueryID, "Title is no longer available.")
		return nil
	}

	siblings := make([]db.CatalogTitle, 0, len(siblingIDs))
	for _, id := range siblingIDs {
		if id == titleID {
			siblings = append(siblings, detail.Title)
			continue
		}
		if d, sErr := h.searcher.Detail(ctx, id, ""); sErr == nil && d != nil {
			siblings = append(siblings, d.Title)
		}
	}
	if len(siblings) == 0 {
		siblings = []db.CatalogTitle{detail.Title}
	}

	textOpts, kb, err := h.buildCatalogHitReply(senderID, detail, siblings, fileIdx)
	if err != nil {
		h.answerCallback(ctx, u.QueryID, "No playable link available for that selection.")
		return nil
	}

	targetPeer, err := resolveInputPeer(u.Peer, e)
	if err != nil {
		if uObj, exists := e.Users[senderID]; exists && uObj != nil {
			targetPeer = uObj.AsInputPeer()
		} else {
			h.answerCallback(ctx, u.QueryID, "")
			return err
		}
	}

	if h.pool != nil && u.MsgID > 0 {
		if primary := h.pool.Primary(); primary != nil && primary.API != nil {
			eb := message.NewSender(primary.API).To(targetPeer).NoWebpage()
			if kb != nil {
				eb = eb.Markup(kb)
			}
			_, editErr := eb.Edit(u.MsgID).StyledText(ctx, textOpts...)
			if editErr == nil {
				h.answerCallback(ctx, u.QueryID, "")
				return nil
			}
			h.log.Debug("Catalog callback edit fallback", zap.Error(editErr))
		}
	}
	h.answerCallback(ctx, u.QueryID, "")
	return nil
}

func (h *Handler) searchCatalogSmart(ctx context.Context, rawQuery string) ([]db.CatalogTitle, error) {
	q := strings.TrimSpace(rawQuery)
	if q == "" {
		return nil, nil
	}
	items, _, err := h.searcher.Search(ctx, q, "", "", "", 6, 0)
	if err != nil {
		return nil, err
	}
	if len(items) > 0 {
		return items, nil
	}

	baseQuery, yearHint := splitQueryAndYear(q)
	if baseQuery == "" || strings.EqualFold(baseQuery, q) {
		return nil, nil
	}
	items, _, err = h.searcher.Search(ctx, baseQuery, "", "", "", 8, 0)
	if err != nil || len(items) == 0 {
		return items, err
	}
	if yearHint > 0 {
		prioritized := make([]db.CatalogTitle, 0, len(items))
		rest := make([]db.CatalogTitle, 0, len(items))
		for _, item := range items {
			if item.Year == yearHint {
				prioritized = append(prioritized, item)
			} else {
				rest = append(rest, item)
			}
		}
		items = append(prioritized, rest...)
	}
	if len(items) > 6 {
		items = items[:6]
	}
	return items, nil
}

func splitQueryAndYear(raw string) (string, int) {
	trimmed := strings.TrimSpace(raw)
	m := reTrailingSearchYear.FindStringSubmatch(trimmed)
	if len(m) != 3 {
		return trimmed, 0
	}
	yr, err := strconv.Atoi(m[2])
	if err != nil || yr < 1900 || yr > 2100 {
		return trimmed, 0
	}
	cleanTitle := strings.TrimSpace(strings.Trim(m[1], "-:| "))
	if cleanTitle == "" {
		return trimmed, 0
	}
	return cleanTitle, yr
}

func (h *Handler) buildCatalogHitReply(senderID int64, detail *db.CatalogTitleDetail, siblings []db.CatalogTitle, fileIdx int) ([]styling.StyledTextOption, tg.ReplyMarkupClass, error) {
	files := playableCatalogFiles(detail)
	if len(files) == 0 {
		return nil, nil, fmt.Errorf("title %d has no indexed playable files", detail.Title.ID)
	}
	if fileIdx < 0 || fileIdx >= len(files) {
		fileIdx = 0
	}
	chosen := files[fileIdx]
	fileName := chosen.FileName
	if strings.TrimSpace(fileName) == "" {
		fileName = detail.Title.Title
		if fileName == "" {
			fileName = fmt.Sprintf("video_%d.mkv", chosen.MsgID)
		}
	}
	mimeType := chosen.MimeType
	if strings.TrimSpace(mimeType) == "" {
		mimeType = "video/x-matroska"
	}

	meta := &tginternal.FileMeta{
		ChannelID: chosen.ChannelID,
		MsgID:     chosen.MsgID,
		FileName:  fileName,
		Size:      chosen.Size,
		MimeType:  mimeType,
	}
	res, err := h.buildGeneratedLink(chosen.ChannelID, chosen.MsgID, meta, senderID, false)
	if err != nil {
		return nil, nil, err
	}

	title := detail.Title
	icon := "🎬"
	typeLabel := "Movie"
	if title.MediaType == "series" {
		icon = "📺"
		typeLabel = "TV Series"
	}
	heading := title.Title
	if title.Year > 0 {
		heading = fmt.Sprintf("%s (%d)", title.Title, title.Year)
	}

	var card strings.Builder
	fmt.Fprintf(&card, "%s %s • %s", icon, heading, typeLabel)
	if title.Rating > 0 {
		fmt.Fprintf(&card, " • ⭐ %.1f", title.Rating)
	}
	card.WriteByte('\n')
	if epLbl := catalogFileBadgeLabel(chosen); epLbl != "" {
		fmt.Fprintf(&card, "🎞 %s", epLbl)
		if chosen.Size > 0 {
			fmt.Fprintf(&card, "  •  💾 %s", formatBytes(chosen.Size))
		}
		card.WriteByte('\n')
	} else if chosen.Size > 0 {
		fmt.Fprintf(&card, "💾 %s\n", formatBytes(chosen.Size))
	}
	fmt.Fprintf(&card, "📄 %s\n", fileName)
	fmt.Fprintf(&card, "⚙️ %s", res.TierLabel)
	if len(files) > 1 {
		fmt.Fprintf(&card, "\n📚 File %d of %d (tap buttons below to switch)", fileIdx+1, len(files))
	}
	if ttl := h.cfg.GetLinkTTL(); ttl > 0 {
		fmt.Fprintf(&card, "\n⏱ Link Lifetime: %s", ttl)
	}

	textOpts := []styling.StyledTextOption{
		styling.Bold("🎬 Found in Library"),
		styling.Plain("\n\n"),
		styling.Blockquote(card.String(), false),
		styling.Plain("\n\n"),
		styling.Bold("⬇️ Download"),
		styling.Italic(" (FDM / 1DM / IDM / Browser)"),
		styling.Plain("\n"),
		styling.Code(res.DownloadURL),
		styling.Plain("\n\n"),
		styling.Bold("🎞 Direct Stream"),
		styling.Italic(" (VLC / MX Player)"),
		styling.Plain("\n"),
		styling.Code(res.StreamURL),
	}
	if h.cfg.WatchPlayerEnabled() {
		textOpts = append(textOpts,
			styling.Plain("\n\n"),
			styling.Bold("▶️ Watch Online: "),
			styling.TextURL("Open Web Player", res.WatchURL),
		)
	}
	if res.MetaURL != "" {
		textOpts = append(textOpts,
			styling.Plain("\n"),
			styling.Bold("📦 Metalink: "),
			styling.TextURL("Download .metalink", res.MetaURL),
		)
	}
	if len(res.MirrorDownloadURLs) > 0 {
		textOpts = append(textOpts, styling.Plain("\n"), styling.Bold("🔁 Worker Mirrors: "))
		for idx, mu := range res.MirrorDownloadURLs {
			if idx > 0 {
				textOpts = append(textOpts, styling.Plain("  •  "))
			}
			textOpts = append(textOpts, styling.TextURL(fmt.Sprintf("Mirror %d", idx+1), mu))
		}
	}
	textOpts = append(textOpts,
		styling.Plain("\n\n💡 "),
		styling.Italic("Send or forward any movie/series file here — I'll generate instant links and automatically add it to the AuroraFlix App."),
	)

	siblingIDs := make([]int64, 0, len(siblings))
	for _, s := range siblings {
		if s.ID > 0 {
			siblingIDs = append(siblingIDs, s.ID)
		}
	}
	if len(siblingIDs) == 0 {
		siblingIDs = []int64{title.ID}
	}

	var rows []tg.KeyboardInlineButtonRow
	if strings.HasPrefix(h.cfg.GetBaseURL(), "https://") {
		var row1 []tg.KeyboardInlineButton
		if len(res.DownloadURL) <= maxCopyButtonTextLen {
			row1 = append(row1, markup.Copy("📋 Copy Download", res.DownloadURL, markup.StyleBgPrimary()))
		}
		row1 = append(row1, markup.URL("⬇️ Download", res.DownloadURL, markup.StyleBgSuccess()))
		rows = append(rows, markup.InlineButtonRow(row1...))

		var row2 []tg.KeyboardInlineButton
		if h.cfg.WatchPlayerEnabled() {
			row2 = append(row2, markup.URL("▶️ Watch Online", res.WatchURL, markup.StyleBgPrimary()))
		}
		if len(res.StreamURL) <= maxCopyButtonTextLen {
			row2 = append(row2, markup.Copy("📋 Copy Stream", res.StreamURL))
		} else {
			row2 = append(row2, markup.URL("🎞 Stream (VLC)", res.StreamURL))
		}
		if len(row2) > 0 {
			rows = append(rows, markup.InlineButtonRow(row2...))
		}
	}

	if len(files) > 1 {
		var fileRow []tg.KeyboardInlineButton
		if len(files) <= 3 {
			for i, f := range files {
				lbl := catalogFileBadgeLabel(f)
				if lbl == "" {
					lbl = fmt.Sprintf("File %d", i+1)
				}
				if i == fileIdx {
					lbl = "✓ " + lbl
				}
				fileRow = append(fileRow, markup.Callback(truncateRunes(lbl, 22), encodeCatalogCallback(title.ID, i, siblingIDs)))
			}
		} else {
			prevIdx := (fileIdx - 1 + len(files)) % len(files)
			nextIdx := (fileIdx + 1) % len(files)
			curLbl := fmt.Sprintf("📄 %d/%d", fileIdx+1, len(files))
			fileRow = append(fileRow,
				markup.Callback("⬅️ Prev", encodeCatalogCallback(title.ID, prevIdx, siblingIDs)),
				markup.Callback(curLbl, encodeCatalogCallback(title.ID, nextIdx, siblingIDs)),
				markup.Callback("Next ➡️", encodeCatalogCallback(title.ID, nextIdx, siblingIDs)),
			)
		}
		if len(fileRow) > 0 {
			rows = append(rows, markup.InlineButtonRow(fileRow...))
		}
	}

	if len(siblings) > 1 {
		var altRow []tg.KeyboardInlineButton
		for _, alt := range siblings {
			if alt.ID == title.ID || alt.ID <= 0 {
				continue
			}
			lbl := alt.Title
			if alt.Year > 0 {
				lbl = fmt.Sprintf("%s (%d)", alt.Title, alt.Year)
			}
			altRow = append(altRow, markup.Callback("🎬 "+truncateRunes(lbl, 20), encodeCatalogCallback(alt.ID, 0, siblingIDs)))
			if len(altRow) >= 2 {
				break
			}
		}
		if len(altRow) > 0 {
			rows = append(rows, markup.InlineButtonRow(altRow...))
		}
	}

	rows = append(rows, h.appActionRow())
	return textOpts, markup.InlineKeyboard(rows...), nil
}

func (h *Handler) buildCatalogMissReply(query string) ([]styling.StyledTextOption, tg.ReplyMarkupClass) {
	q := strings.TrimSpace(query)
	textOpts := []styling.StyledTextOption{
		styling.Bold("🔍 No Match Found Yet"),
		styling.Plain("\n\nNo indexed movie or series matched "),
		styling.Code(q),
		styling.Plain(" in the library yet.\n\n📤 "),
		styling.Bold("Auto-Add Any Movie Yourself:"),
		styling.Plain("\nSend or forward the movie/series file right here — I will reply with high-speed Download & Watch Online links immediately and "),
		styling.Bold("automatically add it to the AuroraFlix App"),
		styling.Plain(" for everyone!"),
	}
	return textOpts, h.appActionKeyboard()
}

func (h *Handler) appActionRow() tg.KeyboardInlineButtonRow {
	row := []tg.KeyboardInlineButton{
		markup.Callback("📲 Download AuroraFlix App", []byte(callbackAppDownload), markup.StyleBgPrimary()),
	}
	if h.cfg != nil {
		baseURL := strings.TrimRight(strings.TrimSpace(h.cfg.GetBaseURL()), "/")
		if strings.HasPrefix(baseURL, "https://") {
			row = append(row, markup.URL("🌐 Website", baseURL))
		}
	}
	return markup.InlineButtonRow(row...)
}

func (h *Handler) appActionKeyboard() tg.ReplyMarkupClass {
	return markup.InlineKeyboard(h.appActionRow())
}

func playableCatalogFiles(detail *db.CatalogTitleDetail) []db.CatalogFile {
	if detail == nil {
		return nil
	}
	if len(detail.Files) > 0 {
		return detail.Files
	}
	if detail.Title.BestMsgID > 0 {
		return []db.CatalogFile{{
			ChannelID:    detail.Title.BestChannelID,
			MsgID:        detail.Title.BestMsgID,
			TitleID:      detail.Title.ID,
			FileName:     detail.Title.BestFileName,
			Size:         detail.Title.BestSize,
			QualityLabel: detail.Title.BestQualityLabel,
		}}
	}
	return nil
}

func catalogFileBadgeLabel(f db.CatalogFile) string {
	var parts []string
	if f.Season > 0 || f.Episode > 0 {
		parts = append(parts, fmt.Sprintf("S%02dE%02d", max(1, f.Season), f.Episode))
	}
	if res := strings.TrimSpace(f.Resolution); res != "" && !strings.EqualFold(res, "other") {
		parts = append(parts, res)
	} else if ql := strings.TrimSpace(f.QualityLabel); ql != "" {
		parts = append(parts, ql)
	}
	return strings.Join(parts, " ")
}

func encodeCatalogCallback(titleID int64, fileIdx int, siblingIDs []int64) []byte {
	base := fmt.Sprintf("%s%d:%d", callbackCatalogPrefix, titleID, max(0, fileIdx))
	if len(siblingIDs) <= 1 || len(base)+2 >= maxCallbackBytes {
		return []byte(base)
	}
	var b strings.Builder
	b.Grow(maxCallbackBytes)
	b.WriteString(base)
	b.WriteByte(':')
	wroteAny := false
	for _, id := range siblingIDs {
		if id <= 0 {
			continue
		}
		tok := strconv.FormatInt(id, 10)
		addLen := len(tok)
		if wroteAny {
			addLen++
		}
		if b.Len()+addLen > maxCallbackBytes {
			break
		}
		if wroteAny {
			b.WriteByte(',')
		}
		b.WriteString(tok)
		wroteAny = true
	}
	if !wroteAny {
		return []byte(base)
	}
	return []byte(b.String())
}

func parseCatalogCallback(data string) (titleID int64, fileIdx int, siblingIDs []int64, ok bool) {
	if !strings.HasPrefix(data, callbackCatalogPrefix) {
		return 0, 0, nil, false
	}
	rest := strings.TrimPrefix(data, callbackCatalogPrefix)
	parts := strings.Split(rest, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, nil, false
	}
	tid, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || tid <= 0 {
		return 0, 0, nil, false
	}
	idx, err := strconv.Atoi(parts[1])
	if err != nil || idx < 0 {
		idx = 0
	}
	if len(parts) == 3 && parts[2] != "" {
		for _, tok := range strings.Split(parts[2], ",") {
			if id, pErr := strconv.ParseInt(tok, 10, 64); pErr == nil && id > 0 {
				siblingIDs = append(siblingIDs, id)
			}
		}
	}
	return tid, idx, siblingIDs, true
}

func stripCommandArg(text string) string {
	fields := strings.Fields(text)
	if len(fields) <= 1 {
		return ""
	}
	return strings.TrimSpace(strings.Join(fields[1:], " "))
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	if maxRunes <= 1 {
		return string(r[:maxRunes])
	}
	return string(r[:maxRunes-1]) + "…"
}
