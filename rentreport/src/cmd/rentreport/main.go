// Command rentreport is the Home Assistant add-on entrypoint.
//
// It wires the Telegram worker and the Ingress panel together and keeps them
// running until the Supervisor stops the add-on.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	// Embed the time zone database so the image does not depend on the base
	// system carrying tzdata. Receipt periods are computed in local time.
	_ "time/tzdata"

	"rentreport/internal/bot"
	"rentreport/internal/config"
	"rentreport/internal/drive"
	"rentreport/internal/google"
	"rentreport/internal/period"
	"rentreport/internal/store"
	"rentreport/internal/telegram"
	"rentreport/internal/web"
)

// version is overridden at build time with the add-on version.
var version = "dev"

// defaultIngressAddr must match ingress_port in config.yaml.
const defaultIngressAddr = "0.0.0.0:8099"

const shutdownTimeout = 5 * time.Second

// Environment overrides, used to run the add-on outside Home Assistant during
// development. They are never set by the Supervisor.
const (
	envOptionsPath = "RENTREPORT_OPTIONS"
	envIngressAddr = "RENTREPORT_ADDR"
	envDataDir     = "RENTREPORT_DATA"
)

func main() {
	if err := run(); err != nil {
		slog.Error("rentreport stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	// A minimal logger until the configured level is known.
	log := newLogger(slog.LevelInfo)

	cfg, err := config.Load(envOr(envOptionsPath, config.DefaultPath))
	if err != nil {
		return err
	}

	log = newLogger(cfg.SlogLevel())
	slog.SetDefault(log)

	logStartup(log, cfg)

	dataDir := envOr(envDataDir, config.DataDir)
	state, err := store.Open(filepath.Join(dataDir, "state.json"))
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	runtime := web.NewRuntime()

	googleAuth := google.New(google.Options{
		ClientID:     cfg.GoogleClientID,
		ClientSecret: cfg.GoogleClientSecret,
		Path:         filepath.Join(dataDir, "google_token.json"),
	})
	archiver := drive.New(drive.Options{
		Tokens:     googleAuth,
		RootFolder: cfg.DriveFolderName,
		Cache:      state,
		Logger:     log.With("component", "drive"),
	})
	log.Info("google drive stage",
		"configured", googleAuth.Configured(), "authorized", googleAuth.Authorized())

	var workers sync.WaitGroup
	startTelegram(ctx, &workers, log, cfg, state, runtime, archiver)

	server := &http.Server{
		Addr: envOr(envIngressAddr, defaultIngressAddr),
		Handler: web.New(web.Options{
			Config:  cfg,
			Store:   state,
			Runtime: runtime,
			Google:  googleAuth,
			Drive:   archiver,
			Version: version,
			Logger:  log,
		}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info("ingress panel listening", "addr", server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		log.Info("shutdown requested")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Warn("ingress panel did not shut down cleanly", "error", err)
	}
	workers.Wait()

	log.Info("rentreport stopped")
	return nil
}

// startTelegram launches the Telegram worker when a token is configured. A
// fatal worker error is surfaced on the panel rather than taking the add-on
// down, so the user can still read what went wrong.
func startTelegram(ctx context.Context, workers *sync.WaitGroup, log *slog.Logger, cfg *config.Config, state *store.Store, runtime *web.Runtime, archiver bot.Archiver) {
	if cfg.TelegramToken == "" {
		log.Warn("telegram_token is not set, the Telegram worker stays idle")
		runtime.SetTelegram(web.WorkerState{Detail: "disabled, no bot token configured"})
		return
	}

	worker := bot.New(bot.Options{
		Client:   telegram.New(cfg.TelegramToken),
		Config:   cfg,
		Store:    state,
		Archiver: archiver,
		Logger:   log.With("worker", "telegram"),
		OnConnect: func(user *telegram.User) {
			runtime.SetTelegram(web.WorkerState{
				Enabled: true,
				Detail:  "connected as @" + user.Username,
			})
		},
	})

	runtime.SetTelegram(web.WorkerState{Detail: "connecting"})

	workers.Add(1)
	go func() {
		defer workers.Done()

		if err := worker.Run(ctx); err != nil {
			log.Error("telegram worker stopped", "error", err)
			runtime.SetTelegram(web.WorkerState{Detail: "stopped", Err: err.Error()})
			return
		}
		runtime.SetTelegram(web.WorkerState{Detail: "stopped"})
	}()
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func newLogger(level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}

// logStartup reports the resolved configuration so the add-on log alone is
// enough to diagnose a bad setup. Secrets are never logged.
func logStartup(log *slog.Logger, cfg *config.Config) {
	now := time.Now().In(cfg.Location())
	current := period.For(now, cfg.RolloverDay)

	log.Info("starting rentreport",
		"version", version,
		"timezone", cfg.Timezone,
		"local_time", now.Format(time.RFC3339),
		"rollover_day", cfg.RolloverDay,
		"current_period", current.String(),
		"drive_folder", cfg.DriveFolderName,
	)

	for _, check := range cfg.Checks() {
		if check.OK {
			log.Debug("setup check passed", "check", check.Name, "detail", check.Detail)
			continue
		}
		log.Warn("setup incomplete", "check", check.Name, "detail", check.Detail)
	}

	if cfg.Ready() {
		log.Info("configuration complete")
	} else {
		log.Warn("configuration incomplete, open the RentReport panel for details")
	}
}
