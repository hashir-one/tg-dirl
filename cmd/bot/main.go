package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gotd/td/tg"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"tg-dirl/internal/bot"
	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
	"tg-dirl/internal/server"
	"tg-dirl/internal/state"
	"tg-dirl/internal/stream"
	tginternal "tg-dirl/internal/tg"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe local /healthz endpoint and exit")
	envPath := flag.String("env", ".env", "optional path to .env file")
	flag.Parse()

	if *healthcheck {
		os.Exit(runHealthcheck())
	}

	args := flag.Args()
	if len(args) > 0 && args[0] == "login" {
		if err := runLogin(*envPath); err != nil {
			fmt.Fprintf(os.Stderr, "login error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := runServer(*envPath); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

func runHealthcheck() int {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func runLogin(envPath string) error {
	cfg, err := config.Load(envPath)
	if err != nil {
		return err
	}
	if err := cfg.ValidateAPICreds(); err != nil {
		return fmt.Errorf("%w (set API_ID and API_HASH in env or %s)", err, envPath)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	fmt.Println("Starting interactive Telegram MTProto user login for >2 GB streaming support...")
	sessionStr, self, err := tginternal.RunInteractiveLogin(ctx, cfg.APIID, cfg.APIHash)
	if err != nil {
		return err
	}

	fmt.Printf("\nAuthenticated as %s %s (ID: %d, Premium: %v)\n",
		self.FirstName, self.LastName, self.ID, self.Premium)
	fmt.Println("Add this account as a member/admin of your LOG_CHANNEL, then set:")
	fmt.Printf("\nUSER_SESSION_STRING=%s\n\n", sessionStr)
	fmt.Println("WARNING: Never run the exact same USER_SESSION_STRING simultaneously on two servers (AUTH_KEY_DUPLICATED).")
	return nil
}

func runServer(envPath string) error {
	cfg, err := config.Load(envPath)
	if err != nil {
		return err
	}
	if err := cfg.ValidateServer(); err != nil {
		return err
	}

	logSink := state.NewLogSink(cfg.AtomicLogLevel)
	log := newTeeLogger(cfg.AtomicLogLevel, logSink)
	defer func() { _ = log.Sync() }()

	if cfg.GeneratedSecret {
		log.Warn("SECRET_KEY is not set; generated an ephemeral key (direct links will invalidate on restart)",
			zap.String("fingerprint", cfg.SecretFingerprint()),
		)
	} else if cfg.PersistedSecret {
		log.Info("Auto-generated SECRET_KEY persisted to DATA_DIR/settings.json",
			zap.String("data_dir", cfg.DataDir),
			zap.String("fingerprint", cfg.SecretFingerprint()),
		)
	}
	if cfg.GeneratedAdminPassword {
		log.Warn("ADMIN_PASSWORD is not set; generated and saved hashed initial admin password (use /admin in Telegram or change it in Admin UI)",
			zap.String("admin_user", cfg.AdminUser),
			zap.String("initial_password", cfg.InitialAdminPassword),
			zap.String("admin_url", cfg.GetBaseURL()+"/admin"),
		)
	}
	if len(cfg.UserSessionStrings) == 0 {
		log.Warn("No USER_SESSION_STRINGS configured; files above 2 GB will be declined until a user session is added (run `tg-dirl login`)")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st := state.NewStore(cfg.DataDir, logSink)
	nodePool := state.NewNodePool(cfg.GetBaseURL, cfg.GetWorkerNodes())
	kaEnabled, kaInterval, _, _ := cfg.GetKeepAliveConfig()
	keepAlive := state.NewKeepAlivePinger(kaEnabled, kaInterval, cfg.GetKeepAliveTargets(), log)
	signer := tgcrypto.NewSigner(cfg.SecretKey)
	dispatcher := tg.NewUpdateDispatcher()
	pool := tginternal.NewPool(cfg, log, dispatcher)
	resolver := tginternal.NewMediaResolver(pool)
	fetcher := stream.NewTelegramFetcher(pool, resolver)
	streamer := stream.NewStreamer(cfg, log, fetcher)
	streamer.SetBandwidthHook(st.Bandwidth.Record)

	httpSrv := server.NewServer(cfg, log, signer, resolver, streamer, pool.Ready)
	httpSrv.AttachAdmin(st, pool, streamer, nodePool)
	httpSrv.AttachKeepAlive(keepAlive)
	keepAlive.Start(ctx)
	if cfg.IsWorkerMode() {
		log.Info("Starting in HTTP worker-only mode (Telegram command polling disabled; sharing SECRET_KEY and LOG_CHANNEL)")
	} else {
		nodePool.Start(ctx)
		_ = bot.NewHandler(cfg, log, pool, resolver, signer, httpSrv, st, nodePool, dispatcher)
	}

	httpErrCh := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			httpErrCh <- err
		}
		close(httpErrCh)
	}()

	if err := pool.Start(ctx); err != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = httpSrv.Shutdown(shutdownCtx)
		cancel()
		return fmt.Errorf("start telegram pool: %w", err)
	}

	select {
	case <-ctx.Done():
		log.Info("Shutdown signal received; draining connections")
	case err := <-httpErrCh:
		if err != nil {
			pool.Stop()
			return fmt.Errorf("http server error: %w", err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Warn("HTTP graceful shutdown timeout", zap.Error(err))
	}
	pool.Stop()
	log.Info("tg-dirl stopped cleanly")
	return nil
}

func newTeeLogger(lvl zap.AtomicLevel, sink *state.LogSink) *zap.Logger {
	encCfg := zap.NewProductionEncoderConfig()
	encCfg.EncodeTime = zapcore.ISO8601TimeEncoder
	consoleCore := zapcore.NewCore(zapcore.NewJSONEncoder(encCfg), zapcore.Lock(os.Stdout), lvl)
	return zap.New(zapcore.NewTee(consoleCore, sink), zap.AddCaller())
}
