// Command rentreport is the Home Assistant add-on entrypoint.
//
// This milestone only loads the add-on options and serves the Ingress status
// panel; Telegram intake, Google Drive archiving and WhatsApp delivery are
// added on top of it.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	// Embed the time zone database so the image does not depend on the base
	// system carrying tzdata. Receipt periods are computed in local time.
	_ "time/tzdata"

	"rentreport/internal/config"
	"rentreport/internal/period"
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

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	addr := envOr(envIngressAddr, defaultIngressAddr)

	server := &http.Server{
		Addr:              addr,
		Handler:           web.New(cfg, version, log).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info("ingress panel listening", "addr", addr)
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

	log.Info("rentreport stopped")
	return nil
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
