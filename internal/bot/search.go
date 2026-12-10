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
	lru "github.com/hashicorp/golang-lru/v2"
	"go.uber.org/zap"

	"tg-dirl/internal/db"
	tginternal "tg-dirl/internal/tg"
)

const (
	callbackCatalogPrefix = "cat:"
	callbackPickPrefix    = "cat:p:"
	callbackFilePrefix    = "cat:f:"
	callbackListPrefix    = "cat:l:"
	searchPageSize        = 8
	maxCallbackBytes      = 64
)

var reTrailingSearchYear = regexp.MustCompile(`^(.*?)(?:\s*[\(\[]?\s*((?:19|20)\d{2})\s*[\)\]]?)$`)

// CatalogSearcher queries indexed movies/series so the Telegram bot can reply with
// a selectable result list and send Watch Online / Download links on click.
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
		styling.Plain(") — I'll list all matching titles so you can tap one to get Download & Watch Online links.\n\n📤 "),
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
		styling.Plain(") to see all matching movies and tap one for Download & Watch Online links.\n• "),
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

	items, total, effectiveQuery, err := h.searchCatalogSmartPage(ctx, rawQuery, 0, searchPageSize)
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

	qKey := h.storeSearchQuery(effectiveQuery)
	textOpts, kb := h.buildCatalogListReply(rawQuery, qKey, items, total, 0, searchPageSize)
	builder := h.replySender(e, u).NoWebpage()
	if kb != nil {
		builder = builder.Markup(kb)
	}
	_, err = builder.StyledText(ctx, textOpts...)
	return err
}

func (h *Handler) handleCatalogCallback(ctx context.Context, senderID int64, dataStr string, e tg.Entities, u *tg.UpdateBotCallbackQuery) error {
	if h.searcher == nil {
		h.answerCallback(ctx, u.QueryID, "Search is currently unavailable.")
		return nil
	}
	if !h.allowRate(senderID) {
		h.answerCallback(ctx, u.QueryID, "⏳ Please wait a few seconds.")
		return nil
	}

	targetPeer, peerErr := resolveInputPeer(u.Peer, e)
	if peerErr != nil {
		if uObj, exists := e.Users[senderID]; exists && uObj != nil {
			targetPeer = uObj.AsInputPeer()
			peerErr = nil
		}
	}

	switch {
	case strings.HasPrefix(dataStr, callbackPickPrefix):
		titleID, err := strconv.ParseInt(strings.TrimPrefix(dataStr, callbackPickPrefix), 10, 64)
		if err != nil || titleID <= 0 {
			h.answerCallback(ctx, u.QueryID, "Invalid selection.")
			return nil
		}
		detail, dErr := h.searcher.Detail(ctx, titleID, "")
		if dErr != nil || detail == nil {
			h.answerCallback(ctx, u.QueryID, "Movie/series is no longer available.")
			return nil
		}
		textOpts, kb, bErr := h.buildCatalogHitReply(senderID, detail, 0)
		if bErr != nil {
			h.answerCallback(ctx, u.QueryID, "No playable link available for that title.")
			return nil
		}
		if peerErr != nil || h.pool == nil {
			h.answerCallback(ctx, u.QueryID, "")
			return peerErr
		}
		primary := h.pool.Primary()
		if primary == nil || primary.API == nil {
			h.answerCallback(ctx, u.QueryID, "Bot not ready yet.")
			return nil
		}
		h.answerCallback(ctx, u.QueryID, "🎬 Sending links...")
		sb := message.NewSender(primary.API).To(targetPeer).NoWebpage()
		if _, isUser := targetPeer.(*tg.InputPeerUser); !isUser && u.MsgID > 0 {
			sb = sb.Reply(u.MsgID)
		}
		if kb != nil {
			sb = sb.Markup(kb)
		}
		_, sErr := sb.StyledText(ctx, textOpts...)
		return sErr

	case strings.HasPrefix(dataStr, callbackFilePrefix):
		titleID, fileIdx, ok := parseCatalogFileCallback(dataStr)
		if !ok {
			h.answerCallback(ctx, u.QueryID, "Invalid file selection.")
			return nil
		}
		detail, dErr := h.searcher.Detail(ctx, titleID, "")
		if dErr != nil || detail == nil {
			h.answerCallback(ctx, u.QueryID, "Title is no longer available.")
			return nil
		}
		textOpts, kb, bErr := h.buildCatalogHitReply(senderID, detail, fileIdx)
		if bErr != nil {
			h.answerCallback(ctx, u.QueryID, "No playable link available for that selection.")
			return nil
		}
		return h.editOrFinishCallback(ctx, targetPeer, peerErr, u, textOpts, kb)

	case strings.HasPrefix(dataStr, callbackListPrefix):
		page, qKey, ok := parseCatalogListCallback(dataStr)
		if !ok {
			h.answerCallback(ctx, u.QueryID, "Search expired. Please type the movie name again.")
			return nil
		}
		query, found := h.lookupSearchQuery(qKey)
		if !found {
			h.answerCallback(ctx, u.QueryID, "Search expired. Please type the movie name again.")
			return nil
		}
		items, total, _, sErr := h.searchCatalogSmartPage(ctx, query, page, searchPageSize)
		if sErr != nil || len(items) == 0 {
			h.answerCallback(ctx, u.QueryID, "No more results.")
			return nil
		}
		textOpts, kb := h.buildCatalogListReply(query, qKey, items, total, page, searchPageSize)
		return h.editOrFinishCallback(ctx, targetPeer, peerErr, u, textOpts, kb)

	default:
		h.answerCallback(ctx, u.QueryID, "")
		return nil
	}
}

func (h *Handler) editOrFinishCallback(ctx context.Context, targetPeer tg.InputPeerClass, peerErr error, u *tg.UpdateBotCallbackQuery, textOpts []styling.StyledTextOption, kb tg.ReplyMarkupClass) error {
	if peerErr != nil {
		h.answerCallback(ctx, u.QueryID, "")
		return peerErr
	}
	if h.pool != nil && u.MsgID > 0 {
		if primary := h.pool.Primary(); primary != nil && primary.API != nil {
			eb := message.NewSender(primary.API).To(targetPeer).NoWebpage()
			if kb != nil {
				eb = eb.Markup(kb)
			}
			_, editErr := eb.Edit(u.MsgID).StyledText(ctx, textOpts...)
			if editErr != nil {
				h.log.Debug("Catalog callback edit error", zap.Error(editErr))
			}
		}
	}
	h.answerCallback(ctx, u.QueryID, "")
	return nil
}

func (h *Handler) searchCatalogSmartPage(ctx context.Context, rawQuery string, page, pageSize int) ([]db.CatalogTitle, int, string, error) {
	q := strings.TrimSpace(rawQuery)
	if q == "" {
		return nil, 0, "", nil
	}
	if page < 0 {
		page = 0
	}
	if pageSize <= 0 {
		pageSize = searchPageSize
	}

	offset := page * pageSize
	items, total, err := h.searcher.Search(ctx, q, "", "", "", pageSize, offset)
	if err != nil {
		return nil, 0, q, err
	}
	if len(items) > 0 || total > 0 || page > 0 {
		return items, total, q, nil
	}

	baseQuery, yearHint := splitQueryAndYear(q)
	if baseQuery == "" || strings.EqualFold(baseQuery, q) {
		return nil, 0, q, nil
	}
	items, total, err = h.searcher.Search(ctx, baseQuery, "", "", "", max(pageSize, 12), 0)
	if err != nil || len(items) == 0 {
		return items, total, baseQuery, err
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
	if len(items) > pageSize {
		items = items[:pageSize]
	}
	return items, total, baseQuery, nil
}

func (h *Handler) storeSearchQuery(q string) string {
	h.searchMu.Lock()
	defer h.searchMu.Unlock()
	if h.searchQueries == nil {
		h.searchQueries, _ = lru.New[string, string](2048)
	}
	h.searchSeq++
	key := strconv.FormatUint(h.searchSeq, 36)
	h.searchQueries.Add(key, q)
	return key
}

func (h *Handler) lookupSearchQuery(key string) (string, bool) {
	h.searchMu.Lock()
	defer h.searchMu.Unlock()
	if h.searchQueries == nil {
		return "", false
	}
	return h.searchQueries.Get(key)
}

func (h *Handler) buildCatalogListReply(displayQuery, qKey string, items []db.CatalogTitle, total, page, pageSize int) ([]styling.StyledTextOption, tg.ReplyMarkupClass) {
	if total < len(items) {
		total = len(items)
	}
	startNum := page*pageSize + 1

	var listBody strings.Builder
	for i, item := range items {
		if i > 0 {
			listBody.WriteByte('\n')
		}
		icon := "🎬"
		if item.MediaType == "series" {
			icon = "📺"
		}
		titleLine := item.Title
		if item.Year > 0 {
			titleLine = fmt.Sprintf("%s (%d)", item.Title, item.Year)
		}
		var extras []string
		if item.Rating > 0 {
			extras = append(extras, fmt.Sprintf("⭐ %.1f", item.Rating))
		}
		if q := strings.TrimSpace(item.BestQualityLabel); q != "" {
			extras = append(extras, q)
		}
		if item.MediaType == "series" && item.EpisodeCount > 0 {
			extras = append(extras, fmt.Sprintf("%d eps", item.EpisodeCount))
		} else if item.FileCount > 1 {
			extras = append(extras, fmt.Sprintf("%d files", item.FileCount))
		}
		if item.BestSize > 0 {
			extras = append(extras, formatBytes(item.BestSize))
		}
		fmt.Fprintf(&listBody, "%d. %s %s", startNum+i, icon, titleLine)
		if len(extras) > 0 {
			fmt.Fprintf(&listBody, " • %s", strings.Join(extras, " • "))
		}
	}

	textOpts := []styling.StyledTextOption{
		styling.Bold("🔍 Search Results for "),
		styling.Code(strings.TrimSpace(displayQuery)),
		styling.Plain(fmt.Sprintf(" (%d found)\n\n", total)),
		styling.Blockquote(listBody.String(), false),
		styling.Plain("\n\n👇 "),
		styling.Bold("Tap any movie/series button below"),
		styling.Plain(" to get Download & Watch Online links.\n\n💡 "),
		styling.Italic("Missing a movie? Send or forward the file here to get instant links & automatically add it to the AuroraFlix App."),
	}

	var rows []tg.KeyboardInlineButtonRow
	for i, item := range items {
		icon := "🎬"
		if item.MediaType == "series" {
			icon = "📺"
		}
		btnTitle := item.Title
		if item.Year > 0 {
			btnTitle = fmt.Sprintf("%s (%d)", item.Title, item.Year)
		}
		if q := strings.TrimSpace(item.BestQualityLabel); q != "" {
			btnTitle = btnTitle + " • " + q
		}
		btnLabel := fmt.Sprintf("%d. %s %s", startNum+i, icon, truncateRunes(btnTitle, 38))
		cbData := []byte(fmt.Sprintf("%s%d", callbackPickPrefix, item.ID))
		rows = append(rows, markup.InlineButtonRow(markup.Callback(btnLabel, cbData)))
	}

	totalPages := (total + pageSize - 1) / pageSize
	if totalPages > 1 || page > 0 {
		var navRow []tg.KeyboardInlineButton
		if page > 0 {
			navRow = append(navRow, markup.Callback("⬅️ Prev", encodeListCallback(page-1, qKey)))
		}
		navRow = append(navRow, markup.Callback(fmt.Sprintf("📄 %d/%d", page+1, max(1, totalPages)), encodeListCallback(page, qKey)))
		if (page+1)*pageSize < total {
			navRow = append(navRow, markup.Callback("Next ➡️", encodeListCallback(page+1, qKey)))
		}
		rows = append(rows, markup.InlineButtonRow(navRow...))
	}

	rows = append(rows, h.appActionRow())
	return textOpts, markup.InlineKeyboard(rows...)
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

func (h *Handler) buildCatalogHitReply(senderID int64, detail *db.CatalogTitleDetail, fileIdx int) ([]styling.StyledTextOption, tg.ReplyMarkupClass, error) {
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
		styling.Bold("🎬 Ready to Stream & Download"),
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
				fileRow = append(fileRow, markup.Callback(truncateRunes(lbl, 22), encodeCatalogFileCallback(title.ID, i)))
			}
		} else {
			prevIdx := (fileIdx - 1 + len(files)) % len(files)
			nextIdx := (fileIdx + 1) % len(files)
			curLbl := fmt.Sprintf("📄 %d/%d", fileIdx+1, len(files))
			fileRow = append(fileRow,
				markup.Callback("⬅️ Prev", encodeCatalogFileCallback(title.ID, prevIdx)),
				markup.Callback(curLbl, encodeCatalogFileCallback(title.ID, nextIdx)),
				markup.Callback("Next ➡️", encodeCatalogFileCallback(title.ID, nextIdx)),
			)
		}
		if len(fileRow) > 0 {
			rows = append(rows, markup.InlineButtonRow(fileRow...))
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

func encodeCatalogFileCallback(titleID int64, fileIdx int) []byte {
	return []byte(fmt.Sprintf("%s%d:%d", callbackFilePrefix, titleID, max(0, fileIdx)))
}

func parseCatalogFileCallback(data string) (titleID int64, fileIdx int, ok bool) {
	if !strings.HasPrefix(data, callbackFilePrefix) {
		return 0, 0, false
	}
	parts := strings.Split(strings.TrimPrefix(data, callbackFilePrefix), ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	tid, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || tid <= 0 {
		return 0, 0, false
	}
	idx, err := strconv.Atoi(parts[1])
	if err != nil || idx < 0 {
		idx = 0
	}
	return tid, idx, true
}

func encodeListCallback(page int, qKey string) []byte {
	if page < 0 {
		page = 0
	}
	return []byte(fmt.Sprintf("%s%d:%s", callbackListPrefix, page, qKey))
}

func parseCatalogListCallback(data string) (page int, qKey string, ok bool) {
	if !strings.HasPrefix(data, callbackListPrefix) {
		return 0, "", false
	}
	parts := strings.SplitN(strings.TrimPrefix(data, callbackListPrefix), ":", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[1]) == "" {
		return 0, "", false
	}
	p, err := strconv.Atoi(parts[0])
	if err != nil || p < 0 {
		return 0, "", false
	}
	return p, parts[1], true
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
