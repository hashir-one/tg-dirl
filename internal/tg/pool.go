package tg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/contrib/middleware/floodwait"
	"github.com/gotd/log/logzap"
	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/dcs"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
	"golang.org/x/sync/semaphore"

	"tg-dirl/internal/config"
)

var (
	ErrNoHealthyWorker     = errors.New("no healthy Telegram streaming worker available")
	ErrUserSessionRequired = errors.New("files larger than 2 GB require at least one configured USER_SESSION_STRING")
)

// WorkerKind distinguishes Bot MTProto workers (<= 2 GB) from User Session workers (up to 4 GB).
type WorkerKind string

const (
	WorkerBot  WorkerKind = "bot"
	WorkerUser WorkerKind = "user"
)

// Worker represents an authenticated MTProto client able to stream chunks from LOG_CHANNEL.
type Worker struct {
	ID          string
	Kind        WorkerKind
	Client      *telegram.Client
	API         *tg.Client
	InflightSem *semaphore.Weighted

	logChannelMu sync.RWMutex
	logChannel   *tg.InputChannel

	activeStreams atomic.Int64
	cooldownUntil atomic.Int64
	floodUntil    atomic.Int64
	healthy       atomic.Bool
	isPremium     atomic.Bool
}

// IsHealthy reports whether the worker is connected and not currently in FLOOD_WAIT cooldown.
func (w *Worker) IsHealthy(now time.Time) bool {
	if w == nil || !w.healthy.Load() {
		return false
	}
	return now.UnixNano() >= w.cooldownUntil.Load()
}

func advanceAtomicDeadline(target *atomic.Int64, d time.Duration) {
	if d <= 0 || target == nil {
		return
	}
	until := time.Now().Add(d).UnixNano()
	for {
		cur := target.Load()
		if cur >= until {
			return
		}
		if target.CompareAndSwap(cur, until) {
			return
		}
	}
}

// MarkCooldown temporarily sidelines the worker for d after a FLOOD_WAIT or transient fault.
func (w *Worker) MarkCooldown(d time.Duration) {
	if w == nil {
		return
	}
	advanceAtomicDeadline(&w.cooldownUntil, d)
}

// NoteFloodWait paces all concurrent chunk goroutines sharing this worker until d elapses.
func (w *Worker) NoteFloodWait(d time.Duration) {
	if w == nil {
		return
	}
	advanceAtomicDeadline(&w.floodUntil, d)
}

// WaitFlood pauses briefly if another goroutine on this worker recently observed FLOOD_WAIT.
func (w *Worker) WaitFlood(ctx context.Context) error {
	if w == nil {
		return nil
	}
	until := w.floodUntil.Load()
	if until <= 0 {
		return nil
	}
	remaining := time.Until(time.Unix(0, until))
	if remaining <= 0 {
		return nil
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ClearCooldown clears any active cooldown so the worker can resume serving immediately.
func (w *Worker) ClearCooldown() {
	if w != nil {
		w.cooldownUntil.Store(0)
	}
}
// ActiveStreams returns the current number of active HTTP streams assigned to this worker.
func (w *Worker) ActiveStreams() int64 {
	return w.activeStreams.Load()
}

// AcquireStream increments active stream count and returns a release closure.
func (w *Worker) AcquireStream() func() {
	w.activeStreams.Add(1)
	return func() {
		w.activeStreams.Add(-1)
	}
}

// FileInvoker returns a DC-pinned media invoker for dcID (falling back to home Client when dcID <= 0).
func (w *Worker) FileInvoker(ctx context.Context, dcID int) (tg.Invoker, error) {
	if dcID > 0 {
		return w.Client.FileDC(ctx, dcID)
	}
	return w.Client, nil
}

// SetLogChannel stores this worker's resolved InputChannel for LOG_CHANNEL.
func (w *Worker) SetLogChannel(ch *tg.InputChannel) {
	w.logChannelMu.Lock()
	w.logChannel = ch
	w.logChannelMu.Unlock()
}

// LogChannel returns this worker's InputChannel for LOG_CHANNEL.
func (w *Worker) LogChannel() (*tg.InputChannel, bool) {
	w.logChannelMu.RLock()
	ch := w.logChannel
	w.logChannelMu.RUnlock()
	if ch == nil {
		return nil, false
	}
	return ch, true
}

// WorkerSnapshot summarizes live worker health for /stats and readiness checks.
type WorkerSnapshot struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Healthy       bool   `json:"healthy"`
	Premium       bool   `json:"premium,omitempty"`
	ActiveStreams int64  `json:"active_streams"`
	CooldownSec   int64  `json:"cooldown_sec"`
}

// Pool coordinates the primary bot client, optional MULTI_TOKENS bot workers,
// and optional USER_SESSION_STRINGS workers for >2 GB streaming.
type Pool struct {
	cfg        *config.Config
	log        *zap.Logger
	dispatcher tg.UpdateDispatcher

	mu         sync.RWMutex
	primary    *Worker
	botWorkers []*Worker
	usrWorkers []*Worker

	rrCursor atomic.Uint64
	ready    atomic.Bool

	poolCtx context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewPool creates a Pool ready to be started with Start.
func NewPool(cfg *config.Config, log *zap.Logger, dispatcher tg.UpdateDispatcher) *Pool {
	return &Pool{
		cfg:        cfg,
		log:        log.Named("tgpool"),
		dispatcher: dispatcher,
	}
}

// Start connects and authenticates the primary bot, worker bots, and user sessions,
// resolving LOG_CHANNEL access hashes for each healthy worker.
func (p *Pool) Start(ctx context.Context) error {
	if p.cfg.SessionDir != "" {
		if err := os.MkdirAll(p.cfg.SessionDir, 0o700); err != nil {
			return fmt.Errorf("create SESSION_DIR %s: %w", p.cfg.SessionDir, err)
		}
	}

	poolCtx, cancel := context.WithCancel(ctx)
	p.mu.Lock()
	p.poolCtx = poolCtx
	p.cancel = cancel
	p.mu.Unlock()

	primaryWorker, err := p.startPrimaryBot(poolCtx)
	if err != nil {
		cancel()
		p.wg.Wait()
		return fmt.Errorf("start primary bot: %w", err)
	}
	p.mu.Lock()
	p.primary = primaryWorker
	p.botWorkers = append(p.botWorkers, primaryWorker)
	p.mu.Unlock()

	for idx, tok := range p.cfg.MultiTokens {
		// Small startup stagger prevents concurrent auth bursts on cold PaaS starts.
		select {
		case <-poolCtx.Done():
			return poolCtx.Err()
		case <-time.After(150 * time.Millisecond):
		}

		id := fmt.Sprintf("bot-%d", idx+1)
		w, err := p.startBotWorker(poolCtx, id, tok)
		if err != nil {
			p.log.Warn("Worker bot failed to start; skipping", zap.String("worker", id), zap.Error(err))
			continue
		}
		p.mu.Lock()
		p.botWorkers = append(p.botWorkers, w)
		p.mu.Unlock()
	}

	for idx, rawSess := range p.cfg.UserSessionStrings {
		select {
		case <-poolCtx.Done():
			return poolCtx.Err()
		case <-time.After(150 * time.Millisecond):
		}

		id := fmt.Sprintf("user-%d", idx+1)
		w, err := p.startUserWorker(poolCtx, id, rawSess)
		if err != nil {
			p.log.Warn("User session worker failed to start; >2GB capacity reduced", zap.String("worker", id), zap.Error(err))
			continue
		}
		p.mu.Lock()
		p.usrWorkers = append(p.usrWorkers, w)
		p.mu.Unlock()
	}

	p.ready.Store(true)
	p.log.Info("Telegram pool started",
		zap.Int("bot_workers", len(p.botWorkers)),
		zap.Int("user_workers", len(p.usrWorkers)),
		zap.String("user_routing", p.cfg.UserSessionRouting),
		zap.Int64("large_threshold_bytes", p.cfg.LargeFileThreshold),
	)
	return nil
}

// Stop shuts down all Telegram clients gracefully.
func (p *Pool) Stop() {
	p.ready.Store(false)
	if p.cancel != nil {
		p.cancel()
	}
	p.wg.Wait()
}

// Ready reports whether the primary bot and LOG_CHANNEL are initialized and connected.
func (p *Pool) Ready() bool {
	return p.ready.Load() && p.primary != nil && p.primary.healthy.Load()
}

// Primary returns the primary bot worker.
func (p *Pool) Primary() *Worker {
	return p.primary
}

// MetaCandidates returns connected healthy workers ordered for LOG_CHANNEL resolution:
// primary bot first, followed by other healthy bot workers, then healthy user workers.
func (p *Pool) MetaCandidates() []*Worker {
	p.mu.RLock()
	primary := p.primary
	bots := append([]*Worker(nil), p.botWorkers...)
	users := append([]*Worker(nil), p.usrWorkers...)
	p.mu.RUnlock()

	seen := make(map[string]struct{}, len(bots)+len(users)+1)
	out := make([]*Worker, 0, len(bots)+len(users)+1)
	add := func(w *Worker) {
		if w == nil || !w.healthy.Load() {
			return
		}
		if _, ok := seen[w.ID]; ok {
			return
		}
		seen[w.ID] = struct{}{}
		out = append(out, w)
	}
	add(primary)
	for _, w := range bots {
		add(w)
	}
	for _, w := range users {
		add(w)
	}
	return out
}

// WorkerByID looks up a connected worker by its ID.
func (p *Pool) WorkerByID(id string) (*Worker, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, w := range p.botWorkers {
		if w.ID == id {
			return w, true
		}
	}
	for _, w := range p.usrWorkers {
		if w.ID == id {
			return w, true
		}
	}
	return nil, false
}

// HasUserWorkers returns true when at least one healthy user-session worker is connected.
func (p *Pool) HasUserWorkers() bool {
	p.mu.RLock()
	users := append([]*Worker(nil), p.usrWorkers...)
	p.mu.RUnlock()

	now := time.Now()
	for _, w := range users {
		if w.healthy.Load() && w.IsHealthy(now) {
			return true
		}
	}
	// Also return true if any user worker exists even while briefly cooling down,
	// so the bot doesn't falsely reject >2GB submissions during a short cooldown.
	for _, w := range users {
		if w.healthy.Load() {
			return true
		}
	}
	return false
}

// LogInputChannel returns the primary bot's InputChannel for LOG_CHANNEL.
func (p *Pool) LogInputChannel() (*tg.InputChannel, error) {
	if p.primary == nil {
		return nil, errors.New("primary bot not initialized")
	}
	ch, ok := p.primary.LogChannel()
	if !ok {
		return nil, errors.New("LOG_CHANNEL not resolved")
	}
	return ch, nil
}

// MetaClient picks an appropriate raw *tg.Client to query channels.getMessages.
func (p *Pool) MetaClient(sizeHint int64) *tg.Client {
	p.mu.RLock()
	bots := append([]*Worker(nil), p.botWorkers...)
	users := append([]*Worker(nil), p.usrWorkers...)
	primary := p.primary
	p.mu.RUnlock()

	if sizeHint > p.cfg.GetLargeFileThreshold() {
		if w, err := p.pickBest(users, nil); err == nil {
			return w.API
		}
	}
	if primary != nil && primary.healthy.Load() {
		return primary.API
	}
	if w, err := p.pickBest(bots, nil); err == nil {
		return w.API
	}
	return nil
}

// AcquireWorker selects the least-loaded healthy worker eligible for fileSize,
// excluding any workers in exclude (used during failover).
func (p *Pool) AcquireWorker(fileSize int64, exclude map[string]bool) (*Worker, error) {
	p.mu.RLock()
	bots := append([]*Worker(nil), p.botWorkers...)
	users := append([]*Worker(nil), p.usrWorkers...)
	p.mu.RUnlock()

	if fileSize > p.cfg.GetLargeFileThreshold() {
		if len(users) == 0 {
			return nil, ErrUserSessionRequired
		}
		w, err := p.pickBest(users, exclude)
		if err != nil {
			return nil, err
		}
		return w, nil
	}

	candidates := bots
	if p.cfg.GetUserSessionRouting() == "all" && len(users) > 0 {
		combined := make([]*Worker, 0, len(bots)+len(users))
		combined = append(combined, bots...)
		combined = append(combined, users...)
		candidates = combined
	}

	return p.pickBest(candidates, exclude)
}

func (p *Pool) pickBest(candidates []*Worker, exclude map[string]bool) (*Worker, error) {
	if len(candidates) == 0 {
		return nil, ErrNoHealthyWorker
	}
	now := time.Now()
	start := int(p.rrCursor.Add(1) % uint64(len(candidates)))

	var best *Worker
	var bestLoad int64 = 1<<62 - 1

	for i := 0; i < len(candidates); i++ {
		w := candidates[(start+i)%len(candidates)]
		if exclude != nil && exclude[w.ID] {
			continue
		}
		if !w.IsHealthy(now) {
			continue
		}
		load := w.ActiveStreams()
		if load < bestLoad {
			best = w
			bestLoad = load
		}
	}
	if best != nil {
		return best, nil
	}

	// Second pass: if every candidate is in cooldown (not excluded), pick the one closest to expiry.
	var soonest *Worker
	var soonestUntil int64 = 1<<62 - 1
	for _, w := range candidates {
		if exclude != nil && exclude[w.ID] || !w.healthy.Load() {
			continue
		}
		until := w.cooldownUntil.Load()
		if until < soonestUntil {
			soonest = w
			soonestUntil = until
		}
	}
	if soonest != nil {
		return soonest, nil
	}
	return nil, ErrNoHealthyWorker
}

// Snapshots returns live telemetry for all configured workers.
func (p *Pool) Snapshots() []WorkerSnapshot {
	p.mu.RLock()
	all := make([]*Worker, 0, len(p.botWorkers)+len(p.usrWorkers))
	all = append(all, p.botWorkers...)
	all = append(all, p.usrWorkers...)
	p.mu.RUnlock()

	now := time.Now()
	out := make([]WorkerSnapshot, 0, len(all))
	for _, w := range all {
		var cd int64
		if until := w.cooldownUntil.Load(); until > now.UnixNano() {
			cd = int64(time.Until(time.Unix(0, until)).Seconds()) + 1
		}
		out = append(out, WorkerSnapshot{
			ID:            w.ID,
			Kind:          string(w.Kind),
			Healthy:       w.healthy.Load(),
			Premium:       w.isPremium.Load(),
			ActiveStreams: w.ActiveStreams(),
			CooldownSec:   cd,
		})
	}
	return out
}

// WorkerPing describes a live MTProto ping check against one worker.
type WorkerPing struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// ClearWorkerCooldown resets the active FLOOD_WAIT cooldown on worker id.
func (p *Pool) ClearWorkerCooldown(id string) bool {
	w, ok := p.WorkerByID(id)
	if !ok {
		return false
	}
	w.ClearCooldown()
	return true
}

// PingWorkers measures MTProto Ping latency across all configured workers.
func (p *Pool) PingWorkers(ctx context.Context) []WorkerPing {
	p.mu.RLock()
	all := make([]*Worker, 0, len(p.botWorkers)+len(p.usrWorkers))
	all = append(all, p.botWorkers...)
	all = append(all, p.usrWorkers...)
	p.mu.RUnlock()

	results := make([]WorkerPing, len(all))
	var wg sync.WaitGroup
	for i, w := range all {
		wg.Add(1)
		go func(idx int, wrk *Worker) {
			defer wg.Done()
			res := WorkerPing{ID: wrk.ID, Kind: string(wrk.Kind)}
			if wrk.Client == nil || !wrk.healthy.Load() {
				res.Error = "not connected"
				results[idx] = res
				return
			}
			pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			start := time.Now()
			if err := wrk.Client.Ping(pCtx); err != nil {
				res.Error = err.Error()
			} else {
				res.OK = true
				res.LatencyMS = time.Since(start).Milliseconds()
			}
			results[idx] = res
		}(i, w)
	}
	wg.Wait()
	return results
}

// AddLiveUserSession starts and connects a newly generated USER_SESSION_STRING into the live pool,
// persists it into settings.json, and makes >2 GB streaming available immediately without restart.
func (p *Pool) AddLiveUserSession(reqCtx context.Context, rawSess string) (*WorkerSnapshot, error) {
	p.mu.RLock()
	poolCtx := p.poolCtx
	nextIdx := len(p.usrWorkers) + 1
	p.mu.RUnlock()

	if poolCtx == nil {
		return nil, errors.New("telegram pool not started")
	}

	id := fmt.Sprintf("user-%d", nextIdx)
	type res struct {
		w   *Worker
		err error
	}
	ch := make(chan res, 1)
	go func() {
		w, err := p.startUserWorker(poolCtx, id, rawSess)
		ch <- res{w: w, err: err}
	}()

	var w *Worker
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		w = r.w
	case <-reqCtx.Done():
		return nil, reqCtx.Err()
	}

	p.mu.Lock()
	p.usrWorkers = append(p.usrWorkers, w)
	p.mu.Unlock()

	if err := p.cfg.AddPersistedUserSession(rawSess); err != nil {
		p.log.Warn("Live user worker connected but failed saving to settings.json", zap.Error(err))
	}

	snap := &WorkerSnapshot{
		ID:      w.ID,
		Kind:    string(w.Kind),
		Healthy: w.healthy.Load(),
		Premium: w.isPremium.Load(),
	}
	return snap, nil
}

func (p *Pool) sessionStorage(name string) telegram.SessionStorage {
	if p.cfg.SessionDir == "" {
		return &session.StorageMemory{}
	}
	return &session.FileStorage{
		Path: filepath.Join(p.cfg.SessionDir, name+".session.json"),
	}
}

func (p *Pool) startPrimaryBot(ctx context.Context) (*Worker, error) {
	waiter := floodwait.NewWaiter().
		WithMaxWait(15 * time.Second).
		WithServerErrorRetries(2).
		WithExempt(tg.UploadGetFileRequestTypeID)

	workerOnly := p.cfg.IsWorkerMode()
	var gaps *updates.Manager
	if !workerOnly {
		gaps = updates.New(updates.Config{
			Handler: p.dispatcher,
			Logger:  logzap.New(p.log.Named("gaps")),
		})
	}

	w := &Worker{
		ID:          "bot-primary",
		Kind:        WorkerBot,
		InflightSem: semaphore.NewWeighted(p.cfg.MaxInflightChunksPerWorker),
	}

	opts := telegram.Options{
		Logger:            logzap.New(p.log.Named("primary")),
		SessionStorage:    p.sessionStorage("primary"),
		NoUpdates:         workerOnly,
		Resolver:          dcs.Plain(dcs.PlainOptions{Network: "tcp4"}),
		FilePoolSize:      int64(p.cfg.TGFilePoolSize),
		FileDCRegularOnly: true,
		MigrationTimeout:  45 * time.Second,
		Middlewares:       []telegram.Middleware{waiter},
	}
	if gaps != nil {
		opts.UpdateHandler = gaps
	}
	client := telegram.NewClient(p.cfg.APIID, p.cfg.APIHash, opts)
	w.Client = client
	w.API = client.API()

	readyCh := make(chan error, 1)
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer w.healthy.Store(false)

		runErr := waiter.Run(ctx, func(ctx context.Context) error {
			return client.Run(ctx, func(ctx context.Context) error {
				self, err := authenticateBot(ctx, client, p.cfg.BotToken)
				if err != nil {
					readyCh <- err
					return err
				}
				ch, err := resolveLogChannel(ctx, client.API(), p.cfg.LogChannel, false)
				if err != nil {
					readyCh <- fmt.Errorf("primary bot cannot access LOG_CHANNEL %q: %w", p.cfg.LogChannel, err)
					return err
				}
				w.SetLogChannel(ch)
				w.healthy.Store(true)
				p.log.Info("Primary bot connected",
					zap.Int64("bot_id", self.ID),
					zap.String("username", self.Username),
					zap.Int64("log_channel_id", ch.ChannelID),
					zap.Bool("worker_only", workerOnly),
				)
				readyCh <- nil

				if workerOnly {
					<-ctx.Done()
					return nil
				}
				return gaps.Run(ctx, client.API(), self.ID, updates.AuthOptions{
					IsBot:  true,
					Forget: true,
				})
			})
		})
		if runErr != nil && !errors.Is(runErr, context.Canceled) {
			select {
			case readyCh <- runErr:
			default:
			}
			p.log.Error("Primary bot exited with error", zap.Error(runErr))
		}
	}()

	select {
	case err := <-readyCh:
		if err != nil {
			return nil, err
		}
		return w, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *Pool) startBotWorker(ctx context.Context, id, token string) (*Worker, error) {
	waiter := floodwait.NewWaiter().
		WithMaxWait(10 * time.Second).
		WithServerErrorRetries(2).
		WithExempt(tg.UploadGetFileRequestTypeID)

	w := &Worker{
		ID:          id,
		Kind:        WorkerBot,
		InflightSem: semaphore.NewWeighted(p.cfg.MaxInflightChunksPerWorker),
	}

	opts := telegram.Options{
		Logger:            logzap.New(p.log.Named(id)),
		SessionStorage:    p.sessionStorage(id),
		NoUpdates:         true,
		Resolver:          dcs.Plain(dcs.PlainOptions{Network: "tcp4"}),
		FilePoolSize:      int64(p.cfg.TGFilePoolSize),
		FileDCRegularOnly: true,
		MigrationTimeout:  45 * time.Second,
		Middlewares:       []telegram.Middleware{waiter},
	}
	client := telegram.NewClient(p.cfg.APIID, p.cfg.APIHash, opts)
	w.Client = client
	w.API = client.API()

	readyCh := make(chan error, 1)
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer w.healthy.Store(false)

		runErr := waiter.Run(ctx, func(ctx context.Context) error {
			return client.Run(ctx, func(ctx context.Context) error {
				self, err := authenticateBot(ctx, client, token)
				if err != nil {
					readyCh <- err
					return err
				}
				ch, err := resolveLogChannel(ctx, client.API(), p.cfg.LogChannel, false)
				if err != nil {
					readyCh <- fmt.Errorf("%s cannot access LOG_CHANNEL %q: %w", id, p.cfg.LogChannel, err)
					return err
				}
				w.SetLogChannel(ch)
				w.healthy.Store(true)
				p.log.Info("Worker bot connected",
					zap.String("worker", id),
					zap.String("username", self.Username),
				)
				readyCh <- nil
				<-ctx.Done()
				return nil
			})
		})
		if runErr != nil && !errors.Is(runErr, context.Canceled) {
			select {
			case readyCh <- runErr:
			default:
			}
			p.log.Warn("Worker bot stopped", zap.String("worker", id), zap.Error(runErr))
		}
	}()

	select {
	case err := <-readyCh:
		if err != nil {
			return nil, err
		}
		return w, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *Pool) startUserWorker(ctx context.Context, id, encodedSession string) (*Worker, error) {
	storage, err := ImportSessionString(ctx, encodedSession)
	if err != nil {
		return nil, err
	}

	waiter := floodwait.NewWaiter().
		WithMaxWait(10 * time.Second).
		WithServerErrorRetries(2).
		WithExempt(tg.UploadGetFileRequestTypeID)

	w := &Worker{
		ID:          id,
		Kind:        WorkerUser,
		InflightSem: semaphore.NewWeighted(p.cfg.MaxInflightChunksPerWorker),
	}

	opts := telegram.Options{
		Logger:            logzap.New(p.log.Named(id)),
		SessionStorage:    storage,
		NoUpdates:         true,
		Resolver:          dcs.Plain(dcs.PlainOptions{Network: "tcp4"}),
		FilePoolSize:      int64(p.cfg.TGFilePoolSize),
		FileDCRegularOnly: true,
		MigrationTimeout:  45 * time.Second,
		Middlewares:       []telegram.Middleware{waiter},
		OnAuthLost: func(_ context.Context, err error) error {
			w.healthy.Store(false)
			p.log.Error("User session authorization lost (check for AUTH_KEY_DUPLICATED across concurrent servers)",
				zap.String("worker", id),
				zap.Error(err),
			)
			return err
		},
	}
	client := telegram.NewClient(p.cfg.APIID, p.cfg.APIHash, opts)
	w.Client = client
	w.API = client.API()

	readyCh := make(chan error, 1)
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer w.healthy.Store(false)

		runErr := waiter.Run(ctx, func(ctx context.Context) error {
			return client.Run(ctx, func(ctx context.Context) error {
				self, err := client.Self(ctx)
				if err != nil {
					readyCh <- fmt.Errorf("%s session unauthorized: %w", id, err)
					return err
				}
				if self.Bot {
					err := fmt.Errorf("%s session belongs to a bot account; user account session required for >2GB", id)
					readyCh <- err
					return err
				}
				ch, err := resolveLogChannel(ctx, client.API(), p.cfg.LogChannel, true)
				if err != nil {
					readyCh <- fmt.Errorf("%s cannot access LOG_CHANNEL %q: %w", id, p.cfg.LogChannel, err)
					return err
				}
				w.SetLogChannel(ch)
				w.isPremium.Store(self.Premium)
				w.healthy.Store(true)
				p.log.Info("User session worker connected (>2GB ready)",
					zap.String("worker", id),
					zap.Int64("user_id", self.ID),
					zap.Bool("premium", self.Premium),
				)
				readyCh <- nil
				<-ctx.Done()
				return nil
			})
		})
		if runErr != nil && !errors.Is(runErr, context.Canceled) {
			select {
			case readyCh <- runErr:
			default:
			}
			p.log.Warn("User session worker stopped", zap.String("worker", id), zap.Error(runErr))
		}
	}()

	select {
	case err := <-readyCh:
		if err != nil {
			return nil, err
		}
		return w, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func authenticateBot(ctx context.Context, client *telegram.Client, token string) (*tg.User, error) {
	if self, err := client.Self(ctx); err == nil && self.Bot {
		return self, nil
	}
	if _, err := client.Auth().Bot(ctx, token); err != nil {
		return nil, fmt.Errorf("bot auth: %w", err)
	}
	self, err := client.Self(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch bot self: %w", err)
	}
	return self, nil
}

func resolveLogChannel(ctx context.Context, api *tg.Client, raw string, allowDialogsFallback bool) (*tg.InputChannel, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("LOG_CHANNEL is empty")
	}

	if strings.HasPrefix(trimmed, "@") || !isNumericChatID(trimmed) {
		username := strings.TrimPrefix(trimmed, "@")
		res, err := api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{
			Username: username,
		})
		if err != nil {
			return nil, fmt.Errorf("resolve username @%s: %w", username, err)
		}
		for _, chat := range res.Chats {
			if ch, ok := chat.(*tg.Channel); ok {
				return &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}, nil
			}
		}
		return nil, fmt.Errorf("@%s is not a channel/supergroup", username)
	}

	cleaned := strings.TrimPrefix(trimmed, "-100")
	cleaned = strings.TrimPrefix(cleaned, "-")
	channelID, err := strconv.ParseInt(cleaned, 10, 64)
	if err != nil || channelID <= 0 {
		return nil, fmt.Errorf("invalid channel ID %q", raw)
	}

	chats, err := api.ChannelsGetChannels(ctx, []tg.InputChannelClass{
		&tg.InputChannel{ChannelID: channelID, AccessHash: 0},
	})
	if err == nil {
		for _, chat := range chats.GetChats() {
			if ch, ok := chat.(*tg.Channel); ok && ch.ID == channelID {
				return &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}, nil
			}
		}
	}

	if allowDialogsFallback {
		dialogs, dErr := api.MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{
			OffsetPeer: &tg.InputPeerEmpty{},
			Limit:      100,
		})
		if dErr == nil {
			var list []tg.ChatClass
			switch d := dialogs.(type) {
			case *tg.MessagesDialogs:
				list = d.Chats
			case *tg.MessagesDialogsSlice:
				list = d.Chats
			}
			for _, chat := range list {
				if ch, ok := chat.(*tg.Channel); ok && ch.ID == channelID {
					return &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}, nil
				}
			}
		}
	}

	if err != nil {
		return nil, fmt.Errorf("channels.getChannels(%d): %w", channelID, err)
	}
	return nil, fmt.Errorf("channel %d not accessible; ensure this account/bot is a member/admin", channelID)
}

func isNumericChatID(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '-' {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
