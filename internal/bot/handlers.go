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
	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"

	"tg-dirl/internal/catalog"
	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
	"tg-dirl/internal/db"
	"tg-dirl/internal/state"
	tginternal "tg-dirl/internal/tg"
)

// CatalogIndexer handles LOG_CHANNEL deduplication, indexing, and backfill synchronization.
type CatalogIndexer interface {
	FindExistingForUpload(ctx context.Context, meta *tginternal.FileMeta) (int, *tginternal.FileMeta, bool)
	IndexChannelMessage(ctx context.Context, msg *tg.Message) (*db.UpsertCatalogResult, error)
	SyncChannelHistory(ctx context.Context, fullRescan bool) (catalog.SyncSummary, error)
}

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
	catalog  CatalogIndexer
	searcher CatalogSearcher

	limitersMu    sync.Mutex
	limiters      *lru.Cache[int64, *rate.Limiter]
	lastRateLim   int
	searchMu      sync.Mutex
	searchSeq     uint64
	searchQueries *lru.Cache[string, string]
	broadcasting  atomic.Bool
	apkPublishSF  singleflight.Group
}

// AttachDB enables persistent user directory, bans, and broadcast support on Handler.
func (h *Handler) AttachDB(database BotDatabase) {
	if h != nil {
		h.db = database
	}
}

// AttachCatalog enables automatic LOG_CHANNEL indexing, cross-user dedup, /sync backfill,
// and in-bot catalog search when the attached catalog service implements CatalogSearcher.
func (h *Handler) AttachCatalog(c CatalogIndexer) {
	if h != nil {
		h.catalog = c
		if cs, ok := c.(CatalogSearcher); ok {
			h.searcher = cs
		} else {
			h.searcher = nil
		}
	}
}

// AttachSearcher sets a CatalogSearcher explicitly (helpful for testing or read-only search).
func (h *Handler) AttachSearcher(cs CatalogSearcher) {
	if h != nil {
		h.searcher = cs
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
	dispatcher.OnBotCallbackQuery(h.onBotCallbackQuery)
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
			_, _ = h.replySender(e, u).Text(ctx, "⛔ Your access to this bot has been restricted by an administrator.")
		}
		return nil
	}
	if !h.cfg.IsUserAllowed(senderID) {
		if isPrivate {
			_, _ = h.replySender(e, u).Text(ctx, "🔒 Access denied. This bot is restricted to authorized users.")
		}
		return nil
	}

	text := strings.TrimSpace(msg.Message)
	if strings.HasPrefix(text, "/") {
		cmd := parseCommand(text)
		switch cmd {
		case "/start", "/help":
			if cmd == "/start" {
				if fields := strings.Fields(text); len(fields) >= 2 && strings.EqualFold(fields[1], "app") {
					return h.handleAppCommand(ctx, senderID, e, u)
				}
			}
			return h.handleStart(ctx, senderID, e, u)
		case "/app", "/download":
			return h.handleAppCommand(ctx, senderID, e, u)
		case "/ping":
			return h.handlePing(ctx, e, u)
		case "/stats":
			return h.handleStats(ctx, senderID, e, u)
		case "/filestats":
			return h.handleFileStats(ctx, senderID, e, u)
		case "/admin":
			return h.handleAdminCommand(ctx, senderID, e, u)
		case "/setapp":
			return h.handleSetAppCommand(ctx, senderID, text, msg, e, u)
		case "/ban":
			return h.handleBanCommand(ctx, senderID, text, true, e, u)
		case "/unban":
			return h.handleBanCommand(ctx, senderID, text, false, e, u)
		case "/maintenance":
			return h.handleMaintenanceCommand(ctx, senderID, text, e, u)
		case "/sync":
			return h.handleSyncCommand(ctx, senderID, text, e, u)
		case "/broadcast":
			return h.handleBroadcastCommand(ctx, senderID, msg, e, u)
		case "/search":
			if h.cfg.IsMaintenanceMode() && !h.cfg.IsOwner(senderID) {
				_, _ = h.replySender(e, u).Text(ctx, "🛠 Bot is currently in maintenance mode. Please try again shortly.")
				return nil
			}
			return h.handleSearchCommand(ctx, senderID, text, e, u)
		case "/link":
			if h.cfg.IsMaintenanceMode() && !h.cfg.IsOwner(senderID) {
				_, _ = h.replySender(e, u).Text(ctx, "🛠 Bot is currently in maintenance mode. Please try again shortly.")
				return nil
			}
			return h.handleLinkCommand(ctx, senderID, text, msg, e, u)
		}
	}

	if msg.Media == nil {
		if isPrivate && text != "" {
			if h.cfg.IsMaintenanceMode() && !h.cfg.IsOwner(senderID) {
				_, _ = h.replySender(e, u).Text(ctx, "🛠 Bot is currently in maintenance mode. Active downloads continue uninterrupted; search and new links will resume shortly.")
				return nil
			}
			return h.handlePlainTextMessage(ctx, senderID, text, e, u)
		}
		return nil
	}

	if h.cfg.IsMaintenanceMode() && !h.cfg.IsOwner(senderID) {
		if isPrivate {
			_, _ = h.replySender(e, u).Text(ctx, "🛠 Bot is currently in maintenance mode. Active downloads continue uninterrupted; new links will resume shortly.")
		}
		return nil
	}

	return h.processMediaMessage(ctx, senderID, msg, e, u)
}

const maxCopyButtonTextLen = 256

type clusterSummary struct {
	LocalBots    int
	RemoteOnline int
	RemoteTotal  int
	RemoteBots   int
	IncludeSelf  bool
	RoutingMode  string
	EngineLabel  string
}

func (h *Handler) clusterInfo() clusterSummary {
	localBots := 0
	if h.pool != nil {
		localBots = h.pool.HealthyBotCount()
	}
	var remoteOnline, remoteTotal, remoteBots int
	if h.nodes != nil {
		remotes := h.nodes.Statuses()
		remoteTotal = len(remotes)
		for _, rn := range remotes {
			if rn.Healthy {
				remoteOnline++
				remoteBots += max(1, rn.BotWorkers)
			}
		}
	}
	routingMode := h.cfg.GetWorkerRoutingMode()
	includeSelf := h.cfg.GetWorkerIncludeSelf()

	var label string
	if remoteOnline > 0 && routingMode != "off" {
		if !includeSelf && (routingMode == "split" || routingMode == "redirect") {
			label = fmt.Sprintf("Cluster Pool (%d worker %s • %d %s, 0-4 GB)",
				remoteBots, pluralWord(remoteBots, "bot", "bots"),
				remoteOnline, pluralWord(remoteOnline, "node", "nodes"))
		} else {
			total := max(1, localBots+remoteBots)
			label = fmt.Sprintf("Cluster Pool (%d %s • %d %s + main, 0-4 GB)",
				total, pluralWord(total, "bot", "bots"),
				remoteOnline, pluralWord(remoteOnline, "node", "nodes"))
		}
	} else {
		n := max(1, localBots)
		label = fmt.Sprintf("Multi-Bot Pool (%d %s, 0-4 GB)", n, pluralWord(n, "bot", "bots"))
	}

	return clusterSummary{
		LocalBots:    localBots,
		RemoteOnline: remoteOnline,
		RemoteTotal:  remoteTotal,
		RemoteBots:   remoteBots,
		IncludeSelf:  includeSelf,
		RoutingMode:  routingMode,
		EngineLabel:  label,
	}
}

func pluralWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

func (h *Handler) buildStartStyled(senderID int64) []styling.StyledTextOption {
	brand := h.cfg.GetBrandName()
	ci := h.clusterInfo()

	var quote strings.Builder
	fmt.Fprintf(&quote, "📦 Max Size: 4 GB (native MTProto)\n")
	fmt.Fprintf(&quote, "⚙️ Engine: %s\n", ci.EngineLabel)
	fmt.Fprintf(&quote, "🎯 Best With: FDM • 1DM • IDM • Aria2 • VLC • MX Player")
	if ttl := h.cfg.GetLinkTTL(); ttl > 0 {
		fmt.Fprintf(&quote, "\n⏱ Link Lifetime: %s", ttl)
	}

	opts := []styling.StyledTextOption{
		styling.Bold(fmt.Sprintf("⚡ %s", brand)),
		styling.Plain("\n"),
		styling.Italic("High-Speed Telegram Direct Link & Stream Bot"),
		styling.Plain("\n\n"),
		styling.Blockquote(quote.String(), false),
		styling.Plain("\n\n"),
		styling.Bold("Commands & Features"),
		styling.Plain("\n• "), styling.Bold("Type any movie name"), styling.Plain(" or "), styling.BotCommand("/search"), styling.Plain(" — Find movies/series in DB & get Watch/Download links"),
		styling.Plain("\n• "), styling.BotCommand("/app"), styling.Plain(" — Download AuroraPlay Android app (APK)"),
		styling.Plain("\n• "), styling.BotCommand("/ping"), styling.Plain(" — Latency & worker health"),
		styling.Plain("\n• "), styling.BotCommand("/filestats"), styling.Plain(" — File & transfer summary"),
		styling.Plain("\n• "), styling.BotCommand("/link"), styling.Plain(" — Reply to media ("), styling.Code("/link 5"), styling.Plain(" up to 25)"),
		styling.Plain("\n• "), styling.BotCommand("/help"), styling.Plain(" — Show this guide"),
	}
	if h.isOwnerOrOpenAdmin(senderID) {
		opts = append(opts,
			styling.Plain("\n\n"),
			styling.Bold("Owner Controls"),
			styling.Plain("\n"),
			styling.BotCommand("/stats"), styling.Plain("  •  "),
			styling.BotCommand("/admin"), styling.Plain("  •  "),
			styling.BotCommand("/setapp"), styling.Plain("  •  "),
			styling.BotCommand("/maintenance"), styling.Plain("\n"),
			styling.BotCommand("/ban"), styling.Plain("  •  "),
			styling.BotCommand("/unban"), styling.Plain("  •  "),
			styling.BotCommand("/sync"), styling.Plain("  •  "),
			styling.BotCommand("/broadcast"),
		)
	}
	opts = append(opts, styling.Plain("\n\n📤 "), styling.Bold("Auto-Add to App: "), styling.Plain("Send or forward any file, video, or audio to generate links — video titles are automatically added to the AuroraPlay App!"))
	return opts
}

func (h *Handler) handleStart(ctx context.Context, senderID int64, e tg.Entities, u *tg.UpdateNewMessage) error {
	_, err := h.replySender(e, u).NoWebpage().Markup(h.buildStartMarkup()).StyledText(ctx, h.buildStartStyled(senderID)...)
	return err
}

func (h *Handler) handlePing(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
	start := time.Now()
	primary := h.pool.Primary()
	if primary == nil {
		return nil
	}
	if err := primary.Client.Ping(ctx); err != nil {
		_, rErr := h.replySender(e, u).Textf(ctx, "❌ Ping failed: %v", err)
		return rErr
	}
	latency := time.Since(start).Round(time.Millisecond)
	ci := h.clusterInfo()

	var quote strings.Builder
	fmt.Fprintf(&quote, "🤖 Local Coordinator Bots: %d ready", ci.LocalBots)
	if ci.RemoteTotal > 0 {
		fmt.Fprintf(&quote, "\n🛰 Remote Workers (%s): %d/%d online (%d streaming %s)",
			ci.RoutingMode, ci.RemoteOnline, ci.RemoteTotal, ci.RemoteBots, pluralWord(ci.RemoteBots, "bot", "bots"))
	}

	_, err := h.replySender(e, u).NoWebpage().StyledText(ctx,
		styling.Bold("🏓 Pong!"),
		styling.Plain("  "),
		styling.Code(latency.String()),
		styling.Plain("\n\n"),
		styling.Blockquote(quote.String(), false),
	)
	return err
}

func (h *Handler) buildStatsStyled(ctx context.Context) []styling.StyledTextOption {
	st := h.stats.Stats()
	snaps := h.pool.Snapshots()
	ci := h.clusterInfo()

	maintText := "OFF"
	if h.cfg.IsMaintenanceMode() {
		maintText = "ON"
	}
	selfPolicy := "offload-only"
	if ci.IncludeSelf {
		selfPolicy = "include-self"
	}

	var overview strings.Builder
	fmt.Fprintf(&overview, "⏱ Uptime: %s  •  🛠 Maint: %s\n", time.Since(st.StartedAt).Round(time.Second), maintText)
	fmt.Fprintf(&overview, "🔀 Routing: %s (%s)\n", ci.RoutingMode, selfPolicy)
	fmt.Fprintf(&overview, "📡 Active: %d  •  📥 Requests: %d\n", st.ActiveStreams, st.TotalRequests)
	fmt.Fprintf(&overview, "💾 Streamed: %s", formatBytes(st.BytesServed))
	if h.db != nil && ctx != nil {
		if active, blocked, banned, err := h.db.UserStats(ctx); err == nil {
			fmt.Fprintf(&overview, "\n👥 Users: %d active • %d blocked • %d banned", active, blocked, banned)
		}
	}

	opts := []styling.StyledTextOption{
		styling.Bold("📊 Cluster Telemetry"),
		styling.Plain("\n\n"),
		styling.Blockquote(overview.String(), false),
		styling.Plain("\n\n"),
		styling.Bold("🤖 Local Pool"),
	}
	for _, w := range snaps {
		icon := "🟢"
		status := "ready"
		if !w.Healthy {
			icon = "🔴"
			status = "down"
		} else if w.CooldownSec > 0 {
			icon = "🟡"
			status = fmt.Sprintf("cooldown %ds", w.CooldownSec)
		}
		opts = append(opts,
			styling.Plain(fmt.Sprintf("\n• %s ", icon)),
			styling.Code(w.ID),
			styling.Plain(fmt.Sprintf(" — %s • %d active", status, w.ActiveStreams)),
		)
	}
	if h.nodes != nil {
		remotes := h.nodes.Statuses()
		if len(remotes) > 0 {
			appendRemoteGroup := func(title string, nodes []state.RemoteNodeStatus) {
				if len(nodes) == 0 {
					return
				}
				opts = append(opts,
					styling.Plain("\n\n"),
					styling.Bold(title),
				)
				for _, rn := range nodes {
					shortURL := strings.TrimPrefix(strings.TrimPrefix(rn.URL, "https://"), "http://")
					if rn.Healthy {
						streamTxt := fmt.Sprintf("%d active", rn.ActiveStreams)
						if rn.MaxConcurrentStreams > 0 {
							streamTxt = fmt.Sprintf("%d/%d active (%dp/%dd)", rn.ActiveStreams, rn.MaxConcurrentStreams, rn.ActiveInline, rn.ActiveDownloads)
						}
						botReady := rn.BotReady
						botTotal := rn.BotTotal
						if botTotal == 0 {
							botTotal = rn.BotWorkers
							botReady = rn.BotWorkers
						}
						speedTxt := ""
						if rn.EWMAChunkBPS > 0 {
							speedTxt = fmt.Sprintf(" • %.1f Mbps", float64(rn.EWMAChunkBPS)*8/1e6)
						}
						memTxt := ""
						if rn.MemLimitMB > 0 && rn.RSSMB > 0 {
							memTxt = fmt.Sprintf(" • %d/%dM", rn.RSSMB, rn.MemLimitMB)
						}
						syncTxt := "pull"
						if rn.SyncSource == "push" {
							syncTxt = "push"
						}
						opts = append(opts,
							styling.Plain("\n• 🟢 "),
							styling.Code(shortURL),
							styling.Plain(fmt.Sprintf(" — %s • %d/%d %s • %s%s%s • score %.1f",
								syncTxt, botReady, botTotal, pluralWord(botTotal, "bot", "bots"), streamTxt, speedTxt, memTxt, rn.LoadScore)),
						)
					} else {
						opts = append(opts,
							styling.Plain("\n• 🔴 "),
							styling.Code(shortURL),
							styling.Plain(fmt.Sprintf(" — offline (%s)", rn.Error)),
						)
					}
				}
			}
			var tier1, tier2 []state.RemoteNodeStatus
			for _, rn := range remotes {
				if rn.Tier == state.NodeTierStreamApp {
					tier1 = append(tier1, rn)
				} else {
					tier2 = append(tier2, rn)
				}
			}
			appendRemoteGroup(fmt.Sprintf("🎬 Tier-1 App Stream Nodes (overflow @ %d%%)", h.cfg.GetStreamOverflowPct()), tier1)
			appendRemoteGroup(fmt.Sprintf("🛰 Tier-2 Download & Overflow Nodes (%s)", ci.RoutingMode), tier2)
		}
	}
	return opts
}

func (h *Handler) handleStats(ctx context.Context, senderID int64, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "🔒 This command is restricted to bot owners.")
		return err
	}
	_, err := h.replySender(e, u).NoWebpage().StyledText(ctx, h.buildStatsStyled(ctx)...)
	return err
}

func (h *Handler) handleFileStats(ctx context.Context, senderID int64, e tg.Entities, u *tg.UpdateNewMessage) error {
	if h.state == nil {
		_, err := h.replySender(e, u).Text(ctx, "File statistics unavailable.")
		return err
	}
	if !h.isOwnerOrOpenAdmin(senderID) && !h.allowRate(senderID) {
		_, _ = h.replySender(e, u).Text(ctx, "⏳ Rate limit exceeded. Please wait briefly.")
		return nil
	}
	sum, err := h.state.GetFileStatsSummary(ctx)
	if err != nil {
		_, rErr := h.replySender(e, u).Textf(ctx, "❌ Failed retrieving statistics: %v", err)
		return rErr
	}

	var card strings.Builder
	fmt.Fprintf(&card, "📅 Today\n   %d %s (%s) • Streamed: %s\n\n",
		sum.TodayFiles, pluralWord(int(sum.TodayFiles), "file", "files"), formatBytes(sum.TodayBytes), formatBytes(sum.TodayStreamed))
	fmt.Fprintf(&card, "🗓 Yesterday\n   %d %s (%s)\n\n",
		sum.YesterdayFiles, pluralWord(int(sum.YesterdayFiles), "file", "files"), formatBytes(sum.YesterdayBytes))
	fmt.Fprintf(&card, "📆 Last 7 Days\n   %d %s (%s)\n\n",
		sum.WeekFiles, pluralWord(int(sum.WeekFiles), "file", "files"), formatBytes(sum.WeekBytes))
	fmt.Fprintf(&card, "🏛 All Time\n   %d %s (%s) • Streamed: %s",
		sum.TotalFiles, pluralWord(int(sum.TotalFiles), "file", "files"), formatBytes(sum.TotalBytes), formatBytes(sum.TotalStreamed))

	_, rErr := h.replySender(e, u).NoWebpage().StyledText(ctx,
		styling.Bold("📈 File & Transfer Stats (UTC)"),
		styling.Plain("\n\n"),
		styling.Blockquote(card.String(), false),
	)
	return rErr
}

func (h *Handler) handleAdminCommand(ctx context.Context, senderID int64, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "🔒 This command is restricted to bot owners.")
		return err
	}
	textOpts, replyMarkup, err := h.buildDynamicAdminReply(senderID)
	if err != nil {
		return err
	}
	builder := h.replySender(e, u).NoWebpage()
	if replyMarkup != nil {
		builder = builder.Markup(replyMarkup)
	}
	_, err = builder.StyledText(ctx, textOpts...)
	return err
}

func (h *Handler) handleBanCommand(ctx context.Context, senderID int64, text string, ban bool, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "🔒 This command is restricted to bot owners.")
		return err
	}
	fields := strings.Fields(text)
	if len(fields) < 2 {
		_, err := h.replySender(e, u).Textf(ctx, "Usage: %s <telegram_user_id>", fields[0])
		return err
	}
	targetID, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || targetID <= 0 {
		_, rErr := h.replySender(e, u).Text(ctx, "❌ Invalid Telegram user ID.")
		return rErr
	}
	if err := h.cfg.BanUser(targetID, ban); err != nil {
		_, rErr := h.replySender(e, u).Textf(ctx, "❌ Failed: %v", err)
		return rErr
	}
	if h.db != nil {
		_ = h.db.SetUserBanned(ctx, targetID, ban)
	}
	action := "unbanned"
	if ban {
		action = "banned"
	}
	_, rErr := h.replySender(e, u).Textf(ctx, "✅ User %d %s and saved.", targetID, action)
	return rErr
}

func (h *Handler) handleMaintenanceCommand(ctx context.Context, senderID int64, text string, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "🔒 This command is restricted to bot owners.")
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
		_, rErr := h.replySender(e, u).Textf(ctx, "❌ Failed saving state: %v", err)
		return rErr
	}
	stateWord := "DISABLED"
	if next {
		stateWord = "ENABLED"
	}
	_, err := h.replySender(e, u).Textf(ctx, "🛠 Maintenance mode is now %s.", stateWord)
	return err
}

func (h *Handler) handleSyncCommand(ctx context.Context, senderID int64, text string, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "🔒 This command is restricted to bot owners.")
		return err
	}
	if h.catalog == nil {
		_, err := h.replySender(e, u).Text(ctx, "Catalog indexing requires PostgreSQL (`DATABASE_URL`).")
		return err
	}
	full := false
	if fields := strings.Fields(text); len(fields) >= 2 && strings.EqualFold(fields[1], "full") {
		full = true
	}
	modeLabel := "incremental"
	if full {
		modeLabel = "full"
	}
	_, _ = h.replySender(e, u).Textf(ctx, "🔄 Running %s LOG_CHANNEL sync for AuroraPlay catalog...", modeLabel)

	sCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	sum, err := h.catalog.SyncChannelHistory(sCtx, full)
	if err != nil {
		_, rErr := h.replySender(e, u).Textf(ctx, "❌ Catalog sync failed: %v", err)
		return rErr
	}

	var card strings.Builder
	fmt.Fprintf(&card, "🔎 Scanned IDs: %d\n", sum.Scanned)
	fmt.Fprintf(&card, "🎬 Indexed Media: %d\n", sum.Indexed)
	fmt.Fprintf(&card, "🛡 Duplicates Skipped/Merged: %d\n", sum.Duplicates)
	fmt.Fprintf(&card, "🗑 Deleted Cleaned: %d\n", sum.Deleted)
	fmt.Fprintf(&card, "📌 Highest Msg ID: %d", sum.MaxMsgID)

	_, err = h.replySender(e, u).NoWebpage().StyledText(ctx,
		styling.Bold("✅ AuroraPlay Catalog Synced"),
		styling.Plain("\n\n"),
		styling.Blockquote(card.String(), false),
	)
	return err
}

func (h *Handler) handleBroadcastCommand(ctx context.Context, senderID int64, msg *tg.Message, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.isOwnerOrOpenAdmin(senderID) {
		_, err := h.replySender(e, u).Text(ctx, "🔒 This command is restricted to bot owners.")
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
		_, err := h.replySender(e, u).Text(ctx, "⏳ A broadcast is already running.")
		return err
	}

	fromPeer, err := resolveInputPeer(msg.PeerID, e)
	if err != nil {
		h.broadcasting.Store(false)
		_, rErr := h.replySender(e, u).Textf(ctx, "❌ Cannot resolve source chat: %v", err)
		return rErr
	}

	targets, err := h.db.ListBroadcastTargets(ctx)
	if err != nil {
		h.broadcasting.Store(false)
		_, rErr := h.replySender(e, u).Textf(ctx, "❌ Failed loading users: %v", err)
		return rErr
	}
	if len(targets) == 0 {
		h.broadcasting.Store(false)
		_, rErr := h.replySender(e, u).Text(ctx, "No active users recorded in database yet.")
		return rErr
	}

	_, _ = h.replySender(e, u).Textf(ctx, "📢 Starting broadcast to %d user(s)...", len(targets))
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
		summary := fmt.Sprintf("✅ Broadcast completed in %s\n• Sent: %d\n• Blocked/Failed: %d\n• Skipped (no hash): %d",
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
		_, _ = h.replySender(e, u).Text(ctx, "⏳ Rate limit exceeded. Please wait a few seconds before sending more requests.")
		return nil
	}

	var lines []styling.StyledTextOption
	lines = append(lines, styling.Bold(fmt.Sprintf("📦 Batch Direct Links (%d files)", len(targets))))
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
			styling.Plain(fmt.Sprintf(" (%s)\n   ⬇️ ", formatBytes(res.Meta.Size))),
			styling.Code(res.DownloadURL),
		)
		if h.cfg.WatchPlayerEnabled() {
			lines = append(lines, styling.Plain("\n   ▶️ "), styling.TextURL("Watch Online", res.WatchURL))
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

	var logMsgID int
	reusedExisting := false
	if h.catalog != nil {
		if existingID, existingMeta, ok := h.catalog.FindExistingForUpload(ctx, meta); ok && existingID > 0 {
			logMsgID = existingID
			if existingMeta != nil {
				meta = existingMeta
			} else {
				meta.MsgID = existingID
			}
			reusedExisting = true
			h.log.Info("Skipped duplicate forward into LOG_CHANNEL",
				zap.Int("reused_msg_id", logMsgID),
				zap.String("file", meta.FileName),
				zap.Int64("doc_id", meta.DocID),
			)
		}
	}

	if !reusedExisting {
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

		var fwdMsg *tg.Message
		logMsgID, fwdMsg, err = tginternal.ExtractForwardedMessage(fwdRes, logCh.ChannelID)
		if err != nil {
			return nil, "", fmt.Errorf("extract forwarded message ID: %w", err)
		}

		if fwdMsg != nil {
			if logMeta, mErr := tginternal.ExtractFileMeta(fwdMsg); mErr == nil {
				h.resolver.Prime(logMeta)
				meta = logMeta
			}
		}

		if h.catalog != nil && logMsgID > 0 {
			indexMsg := fwdMsg
			if indexMsg == nil {
				cloned := *msg
				cloned.ID = logMsgID
				indexMsg = &cloned
			}
			go func(m *tg.Message) {
				iCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				if _, iErr := h.catalog.IndexChannelMessage(iCtx, m); iErr != nil {
					h.log.Debug("Catalog index after forward failed", zap.Int("msg_id", m.ID), zap.Error(iErr))
				}
			}(indexMsg)
		}
	}

	link, err := h.buildGeneratedLink(meta.ChannelID, logMsgID, meta, senderID, true)
	return link, "", err
}

func (h *Handler) buildGeneratedLink(channelID int64, logMsgID int, meta *tginternal.FileMeta, senderID int64, recordRecent bool) (*generatedLink, error) {
	var (
		token string
		err   error
	)
	if channelID > 0 {
		token, err = h.signer.SignForChannel(channelID, logMsgID, h.cfg.GetLinkTTL())
	} else {
		token, err = h.signer.Sign(logMsgID, h.cfg.GetLinkTTL())
	}
	if err != nil {
		return nil, fmt.Errorf("sign token: %w", err)
	}

	baseURL := h.cfg.GetBaseURL()
	escapedName := url.PathEscape(meta.FileName)
	dlURL := fmt.Sprintf("%s/dl/%s/%s", baseURL, token, escapedName)
	streamURL := fmt.Sprintf("%s/stream/%s/%s", baseURL, token, escapedName)
	watchURL := fmt.Sprintf("%s/watch/%s/%s", baseURL, token, escapedName)

	tierLabel := h.clusterInfo().EngineLabel

	if recordRecent && h.state != nil {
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
	}, nil
}

func (h *Handler) buildMediaReply(res *generatedLink) ([]styling.StyledTextOption, tg.ReplyMarkupClass) {
	var metaCard strings.Builder
	fmt.Fprintf(&metaCard, "📄 %s\n", res.Meta.FileName)
	fmt.Fprintf(&metaCard, "💾 %s  •  🎞 %s\n", formatBytes(res.Meta.Size), res.Meta.MimeType)
	fmt.Fprintf(&metaCard, "⚙️ %s", res.TierLabel)
	if ttl := h.cfg.GetLinkTTL(); ttl > 0 {
		fmt.Fprintf(&metaCard, "\n⏱ Expires in: %s", ttl)
	}

	textOpts := []styling.StyledTextOption{
		styling.Bold("⚡ Direct Link Ready"),
		styling.Plain("\n\n"),
		styling.Blockquote(metaCard.String(), false),
		styling.Plain("\n\n"),
		styling.Bold("⬇️ Download"),
		styling.Italic(" (FDM / 1DM / IDM / Browser)"),
		styling.Plain("\n"),
		styling.Code(res.DownloadURL),
		styling.Plain("\n\n"),
		styling.Bold("🎬 Direct Stream"),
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
		if h.cfg.GetWorkerRoutingMode() == "split" {
			textOpts = append(textOpts,
				styling.Plain("\n"),
				styling.Bold("📦 Metalink: "),
				styling.TextURL("Download .metalink (Aria2 / Motrix)", res.MetaURL),
				styling.Plain("\n\n"),
				styling.Italic("💡 Tip: Paste the Download link above directly in FDM / 1DM / IDM to split across all workers."),
			)
		} else {
			textOpts = append(textOpts,
				styling.Plain("\n"),
				styling.Bold("📦 Metalink: "),
				styling.TextURL("Download .metalink", res.MetaURL),
			)
		}
	}
	if len(res.MirrorDownloadURLs) > 0 {
		textOpts = append(textOpts, styling.Plain("\n\n"), styling.Bold("🔁 Worker Mirrors: "))
		for idx, mu := range res.MirrorDownloadURLs {
			if idx > 0 {
				textOpts = append(textOpts, styling.Plain("  •  "))
			}
			textOpts = append(textOpts, styling.TextURL(fmt.Sprintf("Mirror %d", idx+1), mu))
		}
	}
	textOpts = append(textOpts,
		styling.Plain("\n\n✨ "),
		styling.Italic("Auto-Index: Movie & series files sent here are automatically added to the AuroraPlay App! Type any movie name to search."),
	)

	baseURL := h.cfg.GetBaseURL()
	var rows []tg.KeyboardInlineButtonRow
	// Telegram rejects non-HTTPS URLs inside KeyboardButtonURL with BUTTON_URL_INVALID.
	if strings.HasPrefix(baseURL, "https://") {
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
			row2 = append(row2, markup.URL("🎬 Stream (VLC)", res.StreamURL))
		}
		if len(row2) > 0 {
			rows = append(rows, markup.InlineButtonRow(row2...))
		}

		var row3 []tg.KeyboardInlineButton
		if res.MetaURL != "" && strings.HasPrefix(res.MetaURL, "https://") {
			row3 = append(row3, markup.URL("📦 Metalink (.metalink)", res.MetaURL))
		}
		for idx, mu := range res.MirrorDownloadURLs {
			if strings.HasPrefix(mu, "https://") && idx < 2 {
				row3 = append(row3, markup.URL(fmt.Sprintf("🔁 Mirror %d", idx+1), mu))
			}
		}
		if len(row3) > 0 {
			rows = append(rows, markup.InlineButtonRow(row3...))
		}
	}
	rows = append(rows, markup.InlineButtonRow(
		markup.Callback("📲 Download AuroraPlay App", []byte(callbackAppDownload), markup.StyleBgPrimary()),
	))

	return textOpts, markup.InlineKeyboard(rows...)
}

func (h *Handler) processMediaMessage(ctx context.Context, senderID int64, msg *tg.Message, e tg.Entities, u *tg.UpdateNewMessage) error {
	if !h.allowRate(senderID) {
		_, _ = h.replySender(e, u).Text(ctx, "⏳ Rate limit exceeded. Please wait a few seconds before sending more files.")
		return nil
	}

	res, skipReason, err := h.createLinkForMessage(ctx, senderID, msg, e)
	if err != nil {
		h.log.Error("Failed to forward media to LOG_CHANNEL", zap.Error(err), zap.Int("msg_id", msg.ID))
		_, rErr := h.replySender(e, u).Text(ctx, "❌ Failed to archive file for direct linking. Please verify the bot is an admin in LOG_CHANNEL.")
		return rErr
	}
	if skipReason != "" {
		_, rErr := h.replySender(e, u).Textf(ctx, "Skipped: %s", skipReason)
		return rErr
	}

	textOpts, replyMarkup := h.buildMediaReply(res)
	builder := h.replySender(e, u).NoWebpage()
	if replyMarkup != nil {
		builder = builder.Markup(replyMarkup)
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
