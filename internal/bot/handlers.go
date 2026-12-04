package bot

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/telegram/message"
	"github.com/gotd/td/telegram/message/markup"
	"github.com/gotd/td/telegram/message/styling"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	lru "github.com/hashicorp/golang-lru/v2"
	"go.uber.org/zap"
	"golang.org/x/time/rate"

	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
	"tg-dirl/internal/db"
	"tg-dirl/internal/state"
	tginternal "tg-dirl/internal/tg"
)

// BotDatabase defines optional persistent PostgreSQL operations used by bot commands.
type BotDatabase interface {
	UpsertUser(ctx context.Context, userID, accessHash int64, username, firstName string) error
	SetUserBanned(ctx context.Context, userID int64, banned bool) error
	MarkUserBlocked(ctx context.Context, userID int64, blocked bool) error
	ListBroadcastTargets(ctx context.Context) ([]db.UserTarget, error)
	UserStats(ctx context.Context) (active, blocked, banned int64, err error)
}

// ServerStats exposes live streaming telemetry to the owner-only /stats command.
type ServerStats struct {
	ActiveStreams int64
	BytesServed   int64
	TotalRequests int64
	StartedAt     time.Time
}

// StatsProvider returns current HTTP streaming metrics.
type StatsProvider interface {
	Stats() ServerStats
}

// Handler processes Telegram bot updates and converts media messages into direct links.
type Handler struct {
	cfg      *config.Config
	log      *zap.Logger
	pool     *tginternal.Pool
	resolver *tginternal.MediaResolver
	signer   *tgcrypto.Signer
	stats    StatsProvider
	state    *state.Store
	nodes    *state.NodePool
	db       BotDatabase

	limitersMu   sync.Mutex
	limiters     *lru.Cache[int64, *rate.Limiter]
	lastRateLim  int
	broadcasting atomic.Bool
}

// AttachDB enables persistent user directory, bans, and broadcast support on Handler.
func (h *Handler) AttachDB(database BotDatabase) {
	if h != nil {
		h.db = database
	}
}

// NewHandler wires a Handler onto dispatcher.
func NewHandler(
	cfg *config.Config,
	log *zap.Logger,
	pool *tginternal.Pool,
	resolver *tginternal.MediaResolver,
	signer *tgcrypto.Signer,
	stats StatsProvider,
	st *state.Store,
	nodes *state.NodePool,
	dispatcher tg.UpdateDispatcher,
) *Handler {
	limCache, _ := lru.New[int64, *rate.Limiter](10000)
	h := &Handler{
		cfg:         cfg,
		log:         log.Named("bot"),
		pool:        pool,
		resolver:    resolver,
		signer:      signer,
		stats:       stats,
		state:       st,
		nodes:       nodes,
		limiters:    limCache,
		lastRateLim: cfg.GetUserRateLimitPerMin(),
	}

	dispatcher.OnNewMessage(h.onNewMessage)
	return h
}

func (h *Handler) onNewMessage(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
	msg, ok := u.Message.(*tg.Message)
	if !ok || msg.Out {
		return nil
	}

	senderID, isPrivate := extractSenderAndPrivacy(msg)
	if h.db != nil && senderID > 0 {
		var accessHash int64
		var uname, fname string
		if uObj, ok := e.Users[senderID]; ok && uObj != nil {
			accessHash = uObj.AccessHash
			uname = uObj.Username
			fname = uObj.FirstName
		}
		go func(id, hash int64, username, first string) {
			uCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			_ = h.db.UpsertUser(uCtx, id, hash, username, first)
		}(senderID, accessHash, uname, fname)
	}
	if h.cfg.IsUserBanned(senderID) {
		if isPrivate {
			_, _ = h.replySender(e, u).Text(ctx, "Your access to this bot has been restricted by an administrator.")
		}
		return nil
	}
	if !h.cfg.IsUserAllowed(senderID) {
		if isPrivate {
			_, _ = h.replySender(e, u).Text(ctx, "Access denied. This bot is restricted to authorized users.")
		}
		return nil
	}

	text := strings.TrimSpace(msg.Message)
	if strings.HasPrefix(text, "/") {
		cmd := parseCommand(text)
		switch cmd {
		case "/start", "/help":
			return h.handleStart(ctx, e, u)
		case "/ping":
			return h.handlePing(ctx, e, u)
		case "/stats":
			return h.handleStats(ctx, senderID, e, u)
		case "/filestats":
			return h.handleFileStats(ctx, senderID, e, u)
		case "/admin":
			return h.handleAdminCommand(ctx, senderID, e, u)
		case "/ban":
			return h.handleBanCommand(ctx, senderID, text, true, e, u)
		case "/unban":
			return h.handleBanCommand(ctx, senderID, text, false, e, u)
		case "/maintenance":
			return h.handleMaintenanceCommand(ctx, senderID, text, e, u)
		case "/broadcast":
			return h.handleBroadcastCommand(ctx, senderID, msg, e, u)
		case "/link":
			if h.cfg.IsMaintenanceMode() && !h.cfg.IsOwner(senderID) {
				_, _ = h.replySender(e, u).Text(ctx, "Bot is currently in maintenance mode. Please try again shortly.")
				return nil
			}
			return h.handleLinkCommand(ctx, senderID, text, msg, e, u)
		}
	}

	if msg.Media == nil {
		if isPrivate && text != "" {
			_, _ = h.replySender(e, u).Text(ctx, "Send or forward any file, video, audio, or photo to generate a fast Watch / Direct Download link (for IDM / FDM / VLC).")
		}
		return nil
	}

	if h.cfg.IsMaintenanceMode() && !h.cfg.IsOwner(senderID) {
		if isPrivate {
			_, _ = h.replySender(e, u).Text(ctx, "Bot is currently in maintenance mode. Active downloads continue uninterrupted; new link generation will resume shortly.")
		}
		return nil
	}

	return h.processMediaMessage(ctx, senderID, msg, e, u)
}

func (h *Handler) handleStart(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
	brand := h.cfg.GetBrandName()
	lines := []styling.StyledTextOption{
		styling.Bold(fmt.Sprintf("%s — Telegram Direct Link & Stream Bot", brand)),
		styling.Plain("\n\nSend or forward any file, video, audio, or photo and I will generate a fast HTTP direct link with full "),
		styling.Code("Range"),
		styling.Plain(" & resume support for "),
		styling.Bold("IDM, FDM, Aria2, VLC, MX Player"),
		styling.Plain(" and browsers.\n\n"),
		styling.Plain("• Max supported file size: "),
		styling.Bold("4 GB"),
		styling.Plain("\n• Commands: /ping, /filestats, /link (or /link <count> up to 25), /help"),
	}
	if ttl := h.cfg.GetLinkTTL(); ttl > 0 {
		lines = append(lines, styling.Plain(fmt.Sprintf("\n• Link lifetime: %s", ttl)))
	}

	_, err := h.replySender(e, u).NoWebpage().StyledText(ctx, lines...)
	return err
}

func (h *Handler) handlePing(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
	start := time.Now()
	primary := h.pool.Primary()
	if primary == nil {
		return nil
	}
	if err := primary.Client.Ping(ctx); err != nil {
		_, rErr := h.replySender(e, u).Textf(ctx, "Ping failed: %v", err)
		return rErr
	}
	latency := time.Since(start).Round(time.Millisecond)
	snaps := h.pool.Snapshots()

	healthyBots := 0
	for _, s := range snaps {
		if s.Healthy {
			healthyBots++
		}
	}

	_, err := h.replySender(e, u).StyledText(ctx,
		styling.Bold("Pong!"),
		styling.Plain(fmt.Sprintf(" (%s)\nBot workers (0-4 GB): %d", latency, healthyBots)),
	)
	return err
}

func (h *Handler) handleStats(ctx context.Context, senderID int64, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "This command is restricted to bot owners.")
		return err
	}

	st := h.stats.Stats()
	snaps := h.pool.Snapshots()
	var sb strings.Builder
	fmt.Fprintf(&sb, "Uptime: %s | Maintenance: %t\n", time.Since(st.StartedAt).Round(time.Second), h.cfg.IsMaintenanceMode())
	fmt.Fprintf(&sb, "Active streams: %d | Total requests: %d\n", st.ActiveStreams, st.TotalRequests)
	fmt.Fprintf(&sb, "Total streamed: %s\n", formatBytes(st.BytesServed))
	if h.db != nil {
		if active, blocked, banned, err := h.db.UserStats(ctx); err == nil {
			fmt.Fprintf(&sb, "Bot users: active=%d, blocked=%d, banned=%d\n", active, blocked, banned)
		}
	}
	fmt.Fprintf(&sb, "\nWorkers:\n")
	for _, w := range snaps {
		status := "ready"
		if !w.Healthy {
			status = "down"
		} else if w.CooldownSec > 0 {
			status = fmt.Sprintf("cooldown %ds", w.CooldownSec)
		}
		fmt.Fprintf(&sb, "- %s (%s): %s, active=%d\n", w.ID, w.Kind, status, w.ActiveStreams)
	}
	if h.nodes != nil {
		remotes := h.nodes.Statuses()
		if len(remotes) > 0 {
			fmt.Fprintf(&sb, "\nRemote Worker Nodes (%s):\n", h.cfg.GetWorkerRoutingMode())
			for _, rn := range remotes {
				if rn.Healthy {
					fmt.Fprintf(&sb, "- %s: online (%dms, bots=%d, active=%d)\n", rn.URL, rn.LatencyMS, rn.BotWorkers, rn.ActiveStreams)
				} else {
					fmt.Fprintf(&sb, "- %s: offline (%s)\n", rn.URL, rn.Error)
				}
			}
		}
	}

	_, err := h.replySender(e, u).Text(ctx, sb.String())
	return err
}

func (h *Handler) handleFileStats(ctx context.Context, senderID int64, e tg.Entities, u *tg.UpdateNewMessage) error {
	if h.state == nil {
		_, err := h.replySender(e, u).Text(ctx, "File statistics unavailable.")
		return err
	}
	if !h.isOwnerOrOpenAdmin(senderID) && !h.allowRate(senderID) {
		_, _ = h.replySender(e, u).Text(ctx, "Rate limit exceeded. Please wait briefly.")
		return nil
	}
	sum, err := h.state.GetFileStatsSummary(ctx)
	if err != nil {
		_, rErr := h.replySender(e, u).Textf(ctx, "Failed retrieving statistics: %v", err)
		return rErr
	}

	_, rErr := h.replySender(e, u).StyledText(ctx,
		styling.Bold("File & Transfer Statistics (UTC)"),
		styling.Plain(fmt.Sprintf("\n\nToday:\n• Files: %d (%s)\n• Streamed: %s",
			sum.TodayFiles, formatBytes(sum.TodayBytes), formatBytes(sum.TodayStreamed))),
		styling.Plain(fmt.Sprintf("\n\nYesterday:\n• Files: %d (%s)",
			sum.YesterdayFiles, formatBytes(sum.YesterdayBytes))),
		styling.Plain(fmt.Sprintf("\n\nLast 7 Days:\n• Files: %d (%s)",
			sum.WeekFiles, formatBytes(sum.WeekBytes))),
		styling.Plain(fmt.Sprintf("\n\nAll Time:\n• Total Files: %d (%s)\n• Total Streamed: %s",
			sum.TotalFiles, formatBytes(sum.TotalBytes), formatBytes(sum.TotalStreamed))),
	)
	return rErr
}

func (h *Handler) handleAdminCommand(ctx context.Context, senderID int64, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "This command is restricted to bot owners.")
		return err
	}
	baseURL := h.cfg.GetBaseURL()
	tok, err := h.signer.SignAdminSession(fmt.Sprintf("owner:%d", senderID), 5*time.Minute)
	if err != nil {
		return err
	}
	ssoURL := fmt.Sprintf("%s/admin/sso?token=%s", baseURL, url.QueryEscape(tok))
	dashURL := baseURL + "/admin"

	builder := h.replySender(e, u).NoWebpage()
	if strings.HasPrefix(baseURL, "https://") {
		builder = builder.Markup(markup.InlineKeyboard(
			markup.InlineButtonRow(markup.URL("Open Admin Dashboard (5m SSO)", ssoURL)),
		))
	}
	_, err = builder.StyledText(ctx,
		styling.Bold("Admin Panel Access"),
		styling.Plain("\n\nDashboard URL: "), styling.Code(dashURL),
		styling.Plain("\nOne-click owner SSO (expires in 5m):\n"), styling.Code(ssoURL),
	)
	return err
}

func (h *Handler) handleBanCommand(ctx context.Context, senderID int64, text string, ban bool, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "This command is restricted to bot owners.")
		return err
	}
	fields := strings.Fields(text)
	if len(fields) < 2 {
		_, err := h.replySender(e, u).Textf(ctx, "Usage: %s <telegram_user_id>", fields[0])
		return err
	}
	targetID, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || targetID <= 0 {
		_, rErr := h.replySender(e, u).Text(ctx, "Invalid Telegram user ID.")
		return rErr
	}
	if err := h.cfg.BanUser(targetID, ban); err != nil {
		_, rErr := h.replySender(e, u).Textf(ctx, "Failed: %v", err)
		return rErr
	}
	if h.db != nil {
		_ = h.db.SetUserBanned(ctx, targetID, ban)
	}
	action := "unbanned"
	if ban {
		action = "banned"
	}
	_, rErr := h.replySender(e, u).Textf(ctx, "User %d %s and saved.", targetID, action)
	return rErr
}

func (h *Handler) handleMaintenanceCommand(ctx context.Context, senderID int64, text string, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "This command is restricted to bot owners.")
		return err
	}
	fields := strings.Fields(text)
	next := !h.cfg.IsMaintenanceMode()
	if len(fields) >= 2 {
		switch strings.ToLower(fields[1]) {
		case "on", "true", "1":
			next = true
		case "off", "false", "0":
			next = false
		default:
			_, err := h.replySender(e, u).Text(ctx, "Usage: /maintenance [on|off]")
			return err
		}
	}
	if err := h.cfg.SetMaintenance(next); err != nil {
		_, rErr := h.replySender(e, u).Textf(ctx, "Failed saving state: %v", err)
		return rErr
	}
	stateWord := "DISABLED"
	if next {
		stateWord = "ENABLED"
	}
	_, err := h.replySender(e, u).Textf(ctx, "Maintenance mode is now %s.", stateWord)
	return err
}

func (h *Handler) handleBroadcastCommand(ctx context.Context, senderID int64, msg *tg.Message, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "This command is restricted to bot owners.")
		return err
	}
	if h.db == nil {
		_, err := h.replySender(e, u).Text(ctx, "PostgreSQL is required for /broadcast user persistence. Set DATABASE_URL first.")
		return err
	}
	replyHdr, ok := msg.ReplyTo.(*tg.MessageReplyHeader)
	if !ok || replyHdr.ReplyToMsgID <= 0 {
		_, err := h.replySender(e, u).Text(ctx, "Reply to the message you want to broadcast with /broadcast.")
		return err
	}
	if !h.broadcasting.CompareAndSwap(false, true) {
		_, err := h.replySender(e, u).Text(ctx, "A broadcast is already running.")
		return err
	}

	fromPeer, err := resolveInputPeer(msg.PeerID, e)
	if err != nil {
		h.broadcasting.Store(false)
		_, rErr := h.replySender(e, u).Textf(ctx, "Cannot resolve source chat: %v", err)
		return rErr
	}

	targets, err := h.db.ListBroadcastTargets(ctx)
	if err != nil {
		h.broadcasting.Store(false)
		_, rErr := h.replySender(e, u).Textf(ctx, "Failed loading users: %v", err)
		return rErr
	}
	if len(targets) == 0 {
		h.broadcasting.Store(false)
		_, rErr := h.replySender(e, u).Text(ctx, "No active users recorded in database yet.")
		return rErr
	}

	_, _ = h.replySender(e, u).Textf(ctx, "Starting broadcast to %d user(s)...", len(targets))
	srcMsgID := replyHdr.ReplyToMsgID
	replyToUserPeer := &tg.InputPeerUser{UserID: senderID}
	if uObj, ok := e.Users[senderID]; ok && uObj != nil {
		replyToUserPeer.AccessHash = uObj.AccessHash
	}

	go func() {
		defer h.broadcasting.Store(false)
		primary := h.pool.Primary()
		if primary == nil {
			return
		}
		var sent, failed, skipped int
		start := time.Now()
		for _, target := range targets {
			if target.AccessHash == 0 {
				skipped++
				continue
			}
			for {
				randID, rErr := primary.Client.RandInt64()
				if rErr != nil {
					randID = time.Now().UnixNano()
				}
				bCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				_, fErr := primary.API.MessagesForwardMessages(bCtx, &tg.MessagesForwardMessagesRequest{
					FromPeer:   fromPeer,
					ID:         []int{srcMsgID},
					RandomID:   []int64{randID},
					ToPeer:     &tg.InputPeerUser{UserID: target.UserID, AccessHash: target.AccessHash},
					DropAuthor: true,
				})
				cancel()
				if fErr == nil {
					sent++
					break
				}
				if d, ok := tgerr.AsFloodWait(fErr); ok {
					time.Sleep(d + time.Second)
					continue
				}
				if tgerr.Is(fErr, "USER_IS_BLOCKED", "INPUT_USER_DEACTIVATED", "PEER_ID_INVALID") {
					uCtx, uCancel := context.WithTimeout(context.Background(), 3*time.Second)
					_ = h.db.MarkUserBlocked(uCtx, target.UserID, true)
					uCancel()
				}
				failed++
				break
			}
			time.Sleep(80 * time.Millisecond)
		}

		sCtx, sCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer sCancel()
		summary := fmt.Sprintf("Broadcast completed in %s\n• Sent: %d\n• Blocked/Failed: %d\n• Skipped (no hash): %d",
			time.Since(start).Round(time.Second), sent, failed, skipped)
		_, _ = message.NewSender(primary.API).To(replyToUserPeer).Text(sCtx, summary)
	}()
	return nil
}

func (h *Handler) handleLinkCommand(ctx context.Context, senderID int64, text string, msg *tg.Message, e tg.Entities, u *tg.UpdateNewMessage) error {
	replyHdr, ok := msg.ReplyTo.(*tg.MessageReplyHeader)
	if !ok || replyHdr.ReplyToMsgID <= 0 {
		_, err := h.replySender(e, u).Text(ctx, "Reply to a message containing a file/video/photo with /link (or /link 5 for batch up to 25).")
		return err
	}

	batchCount := 1
	fields := strings.Fields(text)
	if len(fields) >= 2 {
		n, err := strconv.Atoi(fields[1])
		if err != nil || n < 1 || n > 25 {
			_, rErr := h.replySender(e, u).Text(ctx, "Batch count must be a number between 1 and 25 (e.g. /link 5).")
			return rErr
		}
		if n > 1 && !h.cfg.BatchLinksEnabled() {
			_, rErr := h.replySender(e, u).Text(ctx, "Batch link generation is disabled by administrator.")
			return rErr
		}
		batchCount = n
	}

	primary := h.pool.Primary()
	if primary == nil {
		return errors.New("primary bot unavailable")
	}

	msgIDs := make([]tg.InputMessageClass, batchCount)
	wantIDs := make([]int, batchCount)
	for i := 0; i < batchCount; i++ {
		id := replyHdr.ReplyToMsgID + i
		wantIDs[i] = id
		msgIDs[i] = &tg.InputMessageID{ID: id}
	}

	var msgsRes tg.MessagesMessagesClass
	var err error
	if chPeer, isCh := msg.PeerID.(*tg.PeerChannel); isCh {
		ch, ok := e.Channels[chPeer.ChannelID]
		if !ok {
			return errors.New("channel entity not found")
		}
		msgsRes, err = primary.API.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
			Channel: &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash},
			ID:      msgIDs,
		})
	} else {
		msgsRes, err = primary.API.MessagesGetMessages(ctx, msgIDs)
	}
	if err != nil {
		_, _ = h.replySender(e, u).Textf(ctx, "Could not fetch replied message(s): %v", err)
		return nil
	}

	if batchCount == 1 {
		target := firstMessageFromResult(msgsRes, replyHdr.ReplyToMsgID)
		if target == nil || target.Media == nil {
			_, _ = h.replySender(e, u).Text(ctx, "The replied message does not contain downloadable media.")
			return nil
		}
		return h.processMediaMessage(ctx, senderID, target, e, u)
	}

	targets := collectMessagesFromResult(msgsRes, wantIDs)
	if len(targets) == 0 {
		_, _ = h.replySender(e, u).Text(ctx, "No downloadable media found in that message range.")
		return nil
	}

	return h.processBatchMedia(ctx, senderID, targets, e, u)
}

func (h *Handler) processBatchMedia(ctx context.Context, senderID int64, targets []*tg.Message, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.allowRate(senderID) {
		_, _ = h.replySender(e, u).Text(ctx, "Rate limit exceeded. Please wait a few seconds before sending more requests.")
		return nil
	}

	var lines []styling.StyledTextOption
	lines = append(lines, styling.Bold(fmt.Sprintf("Batch Direct Links (%d files)", len(targets))))
	processed := 0

	for _, target := range targets {
		res, skipReason, err := h.createLinkForMessage(ctx, senderID, target, e)
		if err != nil {
			h.log.Warn("Batch item failed", zap.Int("msg_id", target.ID), zap.Error(err))
			continue
		}
		if skipReason != "" {
			lines = append(lines, styling.Plain(fmt.Sprintf("\n\n• Skipped (%s)", skipReason)))
			continue
		}
		processed++
		lines = append(lines,
			styling.Plain(fmt.Sprintf("\n\n%d. ", processed)),
			styling.Bold(res.Meta.FileName),
			styling.Plain(fmt.Sprintf(" (%s)\nDL: ", formatBytes(res.Meta.Size))),
			styling.Code(res.DownloadURL),
		)
		if h.cfg.WatchPlayerEnabled() {
			lines = append(lines, styling.Plain("\nWatch: "), styling.Code(res.WatchURL))
		}
		time.Sleep(250 * time.Millisecond)
	}

	if processed == 0 && len(lines) == 1 {
		_, err := h.replySender(e, u).Text(ctx, "Could not generate links for any media in that batch.")
		return err
	}
	_, err := h.replySender(e, u).NoWebpage().StyledText(ctx, lines...)
	return err
}

type generatedLink struct {
	Meta               *tginternal.FileMeta
	Token              string
	DownloadURL        string
	StreamURL          string
	WatchURL           string
	MetaURL            string
	MirrorDownloadURLs []string
	TierLabel          string
}

func (h *Handler) createLinkForMessage(ctx context.Context, senderID int64, msg *tg.Message, e tg.Entities) (*generatedLink, string, error) {
	meta, err := tginternal.ExtractFileMeta(msg)
	if err != nil {
		if errors.Is(err, tginternal.ErrUnsupportedMedia) {
			return nil, "unsupported media", nil
		}
		return nil, "", err
	}

	fromPeer, err := resolveInputPeer(msg.PeerID, e)
	if err != nil {
		return nil, "", fmt.Errorf("resolve source peer: %w", err)
	}
	logCh, err := h.pool.LogInputChannel()
	if err != nil {
		return nil, "", err
	}
	primary := h.pool.Primary()
	if primary == nil {
		return nil, "", errors.New("primary bot not ready")
	}

	randID, err := primary.Client.RandInt64()
	if err != nil {
		randID = time.Now().UnixNano()
	}

	fwdRes, err := primary.API.MessagesForwardMessages(ctx, &tg.MessagesForwardMessagesRequest{
		FromPeer:   fromPeer,
		ID:         []int{msg.ID},
		RandomID:   []int64{randID},
		ToPeer:     &tg.InputPeerChannel{ChannelID: logCh.ChannelID, AccessHash: logCh.AccessHash},
		DropAuthor: h.cfg.GetLogDropAuthor(),
	})
	if err != nil {
		return nil, "", fmt.Errorf("forward media to LOG_CHANNEL: %w", err)
	}

	logMsgID, fwdMsg, err := tginternal.ExtractForwardedMessage(fwdRes, logCh.ChannelID)
	if err != nil {
		return nil, "", fmt.Errorf("extract forwarded message ID: %w", err)
	}

	if fwdMsg != nil {
		if logMeta, mErr := tginternal.ExtractFileMeta(fwdMsg); mErr == nil {
			h.resolver.Prime(logMeta)
			meta = logMeta
		}
	}

	token, err := h.signer.Sign(logMsgID, h.cfg.GetLinkTTL())
	if err != nil {
		return nil, "", fmt.Errorf("sign token: %w", err)
	}

	baseURL := h.cfg.GetBaseURL()
	escapedName := url.PathEscape(meta.FileName)
	dlURL := fmt.Sprintf("%s/dl/%s/%s", baseURL, token, escapedName)
	streamURL := fmt.Sprintf("%s/stream/%s/%s", baseURL, token, escapedName)
	watchURL := fmt.Sprintf("%s/watch/%s/%s", baseURL, token, escapedName)

	tierLabel := fmt.Sprintf("Multi-Bot Pool (%d bot, 0-4 GB)", max(1, h.pool.HealthyBotCount()))
	if bots := h.pool.HealthyBotCount(); bots > 1 {
		tierLabel = fmt.Sprintf("Multi-Bot Pool (%d bots, 0-4 GB)", bots)
	}

	if h.state != nil {
		h.state.RecordFile(state.RecentFile{
			MsgID:       logMsgID,
			Token:       token,
			FileName:    meta.FileName,
			Size:        meta.Size,
			MimeType:    meta.MimeType,
			Engine:      tierLabel,
			RequestedBy: senderID,
		})
	}

	var mirrorURLs []string
	var metaURL string
	routingMode := h.cfg.GetWorkerRoutingMode()
	if h.nodes != nil && routingMode != "off" {
		mirrors := h.nodes.HealthyMirrors()
		if len(mirrors) > 0 {
			metaURL = fmt.Sprintf("%s/meta/%s/%s.metalink", baseURL, token, escapedName)
			if routingMode == "mirror" {
				for _, mBase := range mirrors {
					mirrorURLs = append(mirrorURLs, fmt.Sprintf("%s/dl/%s/%s", mBase, token, escapedName))
					if len(mirrorURLs) >= 3 {
						break
					}
				}
			}
		}
	}

	return &generatedLink{
		Meta:               meta,
		Token:              token,
		DownloadURL:        dlURL,
		StreamURL:          streamURL,
		WatchURL:           watchURL,
		MetaURL:            metaURL,
		MirrorDownloadURLs: mirrorURLs,
		TierLabel:          tierLabel,
	}, "", nil
}

func (h *Handler) processMediaMessage(ctx context.Context, senderID int64, msg *tg.Message, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.allowRate(senderID) {
		_, _ = h.replySender(e, u).Text(ctx, "Rate limit exceeded. Please wait a few seconds before sending more files.")
		return nil
	}

	res, skipReason, err := h.createLinkForMessage(ctx, senderID, msg, e)
	if err != nil {
		h.log.Error("Failed to forward media to LOG_CHANNEL", zap.Error(err), zap.Int("msg_id", msg.ID))
		_, rErr := h.replySender(e, u).Text(ctx, "Failed to archive file for direct linking. Please verify the bot is an admin in LOG_CHANNEL.")
		return rErr
	}
	if skipReason != "" {
		_, rErr := h.replySender(e, u).Textf(ctx, "Skipped: %s", skipReason)
		return rErr
	}

	textOpts := []styling.StyledTextOption{
		styling.Bold("Direct Link Ready"),
		styling.Plain("\n\nFile: "), styling.Code(res.Meta.FileName),
		styling.Plain("\nSize: "), styling.Bold(formatBytes(res.Meta.Size)),
		styling.Plain("\nType: "), styling.Code(res.Meta.MimeType),
		styling.Plain("\nEngine: "), styling.Plain(res.TierLabel),
		styling.Plain("\n\nDownload (IDM / FDM):\n"), styling.Code(res.DownloadURL),
	}
	if h.cfg.GetWorkerRoutingMode() == "split" && res.MetaURL != "" {
		textOpts = append(textOpts, styling.Italic("\n(Multi-server split active: paste the Download link above directly in FDM/IDM — do NOT paste .metalink in FDM 6)"))
	}
	textOpts = append(textOpts, styling.Plain("\n\nDirect Stream (VLC / MX):\n"), styling.Code(res.StreamURL))
	if h.cfg.WatchPlayerEnabled() {
		textOpts = append(textOpts, styling.Plain("\n\nWatch Online:\n"), styling.Code(res.WatchURL))
	}
	if res.MetaURL != "" {
		textOpts = append(textOpts, styling.Plain("\n\nMetalink (Aria2 / Motrix / FDM 3.x):\n"), styling.Code(res.MetaURL))
	}
	if len(res.MirrorDownloadURLs) > 0 {
		textOpts = append(textOpts, styling.Plain("\n\nFast Worker Mirrors (Aria2 / IDM):"))
		for idx, mu := range res.MirrorDownloadURLs {
			textOpts = append(textOpts, styling.Plain(fmt.Sprintf("\n• Mirror %d: ", idx+1)), styling.Code(mu))
		}
	}

	baseURL := h.cfg.GetBaseURL()
	builder := h.replySender(e, u).NoWebpage()
	// Telegram rejects non-HTTPS URLs inside KeyboardButtonURL with BUTTON_URL_INVALID.
	if strings.HasPrefix(baseURL, "https://") {
		var rows []tg.KeyboardInlineButtonRow
		if h.cfg.WatchPlayerEnabled() {
			rows = append(rows,
				markup.InlineButtonRow(
					markup.URL("Watch Online", res.WatchURL),
					markup.URL("Download (IDM / FDM)", res.DownloadURL),
				),
				markup.InlineButtonRow(
					markup.URL("Direct Stream", res.StreamURL),
				),
			)
		} else {
			rows = append(rows,
				markup.InlineButtonRow(
					markup.URL("Download (IDM / FDM)", res.DownloadURL),
					markup.URL("Direct Stream", res.StreamURL),
				),
			)
		}
		if res.MetaURL != "" && strings.HasPrefix(res.MetaURL, "https://") {
			rows = append(rows, markup.InlineButtonRow(markup.URL("Metalink (Aria2 / Motrix)", res.MetaURL)))
		}
		var mirrorBtns []tg.KeyboardInlineButton
		for idx, mu := range res.MirrorDownloadURLs {
			if strings.HasPrefix(mu, "https://") && idx < 2 {
				mirrorBtns = append(mirrorBtns, markup.URL(fmt.Sprintf("Mirror %d (IDM)", idx+1), mu))
			}
		}
		if len(mirrorBtns) > 0 {
			rows = append(rows, markup.InlineButtonRow(mirrorBtns...))
		}
		builder = builder.Markup(markup.InlineKeyboard(rows...))
	}

	_, err = builder.StyledText(ctx, textOpts...)
	return err
}

func (h *Handler) replySender(e tg.Entities, u *tg.UpdateNewMessage) *message.Builder {
	return message.NewSender(h.pool.Primary().API).Reply(e, u)
}

func (h *Handler) isOwnerOrOpenAdmin(userID int64) bool {
	return h.cfg.IsOwner(userID)
}

func (h *Handler) allowRate(userID int64) bool {
	limPerMin := h.cfg.GetUserRateLimitPerMin()
	if limPerMin <= 0 || userID <= 0 {
		return true
	}
	if h.cfg.IsOwner(userID) {
		return true
	}
	h.limitersMu.Lock()
	if h.lastRateLim != limPerMin {
		h.limiters.Purge()
		h.lastRateLim = limPerMin
	}
	lim, ok := h.limiters.Get(userID)
	if !ok {
		perSec := rate.Limit(float64(limPerMin) / 60.0)
		burst := limPerMin
		if burst > 5 {
			burst = 5
		}
		if burst < 1 {
			burst = 1
		}
		lim = rate.NewLimiter(perSec, burst)
		h.limiters.Add(userID, lim)
	}
	h.limitersMu.Unlock()
	return lim.Allow()
}

func extractSenderAndPrivacy(msg *tg.Message) (senderID int64, isPrivate bool) {
	if p, ok := msg.PeerID.(*tg.PeerUser); ok {
		return p.UserID, true
	}
	if msg.FromID != nil {
		if p, ok := msg.FromID.(*tg.PeerUser); ok {
			return p.UserID, false
		}
	}
	return 0, false
}

func resolveInputPeer(peer tg.PeerClass, e tg.Entities) (tg.InputPeerClass, error) {
	switch p := peer.(type) {
	case *tg.PeerUser:
		if u, ok := e.Users[p.UserID]; ok {
			return u.AsInputPeer(), nil
		}
		return &tg.InputPeerUser{UserID: p.UserID}, nil
	case *tg.PeerChat:
		return &tg.InputPeerChat{ChatID: p.ChatID}, nil
	case *tg.PeerChannel:
		if ch, ok := e.Channels[p.ChannelID]; ok {
			return ch.AsInputPeer(), nil
		}
		return nil, fmt.Errorf("missing channel entity %d", p.ChannelID)
	default:
		return nil, fmt.Errorf("unsupported peer type %T", peer)
	}
}

func firstMessageFromResult(res tg.MessagesMessagesClass, wantID int) *tg.Message {
	var list []tg.MessageClass
	switch v := res.(type) {
	case *tg.MessagesMessages:
		list = v.Messages
	case *tg.MessagesMessagesSlice:
		list = v.Messages
	case *tg.MessagesChannelMessages:
		list = v.Messages
	}
	for _, m := range list {
		if msg, ok := m.(*tg.Message); ok && msg.ID == wantID {
			return msg
		}
	}
	return nil
}

func collectMessagesFromResult(res tg.MessagesMessagesClass, wantIDs []int) []*tg.Message {
	var list []tg.MessageClass
	switch v := res.(type) {
	case *tg.MessagesMessages:
		list = v.Messages
	case *tg.MessagesMessagesSlice:
		list = v.Messages
	case *tg.MessagesChannelMessages:
		list = v.Messages
	}
	byID := make(map[int]*tg.Message, len(list))
	for _, m := range list {
		if msg, ok := m.(*tg.Message); ok && msg.Media != nil {
			byID[msg.ID] = msg
		}
	}
	out := make([]*tg.Message, 0, len(wantIDs))
	for _, id := range wantIDs {
		if msg, ok := byID[id]; ok {
			out = append(out, msg)
		}
	}
	return out
}

func parseCommand(text string) string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return ""
	}
	cmd := strings.ToLower(fields[0])
	if at := strings.IndexByte(cmd, '@'); at > 0 {
		cmd = cmd[:at]
	}
	return cmd
}

func formatBytes(b int64) string {
	const (
		kiB = 1024
		miB = 1024 * kiB
		giB = 1024 * miB
	)
	switch {
	case b >= giB:
		return fmt.Sprintf("%.2f GiB", float64(b)/float64(giB))
	case b >= miB:
		return fmt.Sprintf("%.2f MiB", float64(b)/float64(miB))
	case b >= kiB:
		return fmt.Sprintf("%.2f KiB", float64(b)/float64(kiB))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
