// Command rentreport is the Home Assistant add-on entrypoint.
//
// It wires the Telegram worker and the Ingress panel together and keeps them
// running until the Supervisor stops the add-on.
package main

import (
	"context"
	"errors"
	"fmt"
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
	"rentreport/internal/hass"
	"rentreport/internal/lang"
	"rentreport/internal/period"
	"rentreport/internal/store"
	"rentreport/internal/telegram"
	"rentreport/internal/web"
	"rentreport/internal/whatsapp"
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

	notify := &notifier{log: log, t: cfg.Lang()}
	messenger := whatsapp.New(whatsapp.Options{
		Path:       filepath.Join(dataDir, "whatsapp.db"),
		DeviceName: "RentReport",
		Logger:     log.With("component", "whatsapp"),
		OnStatus:   notify.onStatus,
	})

	bridge := hass.New(hass.Options{
		Config:  cfg,
		Store:   state,
		Drive:   archiver,
		Session: messenger,
		Broker: hass.Broker{
			Host:     cfg.MQTTHost,
			Port:     cfg.MQTTPort,
			Username: cfg.MQTTUsername,
			Password: cfg.MQTTPassword,
		},
		Version: version,
		Logger:  log.With("component", "hass"),
	})
	notify.setNudge(bridge.Nudge)

	var workers sync.WaitGroup
	worker := startTelegram(ctx, &workers, log, cfg, state, runtime, archiver, messenger, bridge.Nudge)
	if worker != nil {
		notify.setSender(func(text string) { worker.Notify(ctx, text) })
	}
	startWhatsApp(ctx, &workers, log, messenger)
	startHomeAssistant(ctx, &workers, log, bridge)

	workers.Add(1)
	go func() {
		defer workers.Done()

		notify.watchSession(ctx, messenger.Status, cfg.WhatsAppAlertAfter())
	}()

	server := &http.Server{
		Addr: envOr(envIngressAddr, defaultIngressAddr),
		Handler: web.New(web.Options{
			Config:        cfg,
			Store:         state,
			Runtime:       runtime,
			Google:        googleAuth,
			Drive:         archiver,
			WhatsApp:      messenger,
			HomeAssistant: bridge,
			Version:       version,
			Logger:        log,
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
func startTelegram(ctx context.Context, workers *sync.WaitGroup, log *slog.Logger, cfg *config.Config, state *store.Store, runtime *web.Runtime, archiver bot.Archiver, messenger bot.Messenger, onChange func()) *bot.Bot {
	if cfg.TelegramToken == "" {
		log.Warn("telegram_token is not set, the Telegram worker stays idle")
		runtime.SetTelegram(web.WorkerState{Detail: lang.Msg("tg.disabled")})
		return nil
	}

	worker := bot.New(bot.Options{
		Client:    telegram.New(cfg.TelegramToken),
		Config:    cfg,
		Store:     state,
		Archiver:  archiver,
		Messenger: messenger,
		OnChange:  onChange,
		Logger:    log.With("worker", "telegram"),
		OnConnect: func(user *telegram.User) {
			runtime.SetTelegram(web.WorkerState{
				Enabled: true,
				Detail:  lang.Msg("tg.connected", user.Username),
			})
		},
	})

	runtime.SetTelegram(web.WorkerState{Detail: lang.Msg("tg.connecting")})

	workers.Add(1)
	go func() {
		defer workers.Done()

		if err := worker.Run(ctx); err != nil {
			log.Error("telegram worker stopped", "error", err)
			runtime.SetTelegram(web.WorkerState{Detail: lang.Msg("tg.stopped"), Err: err.Error()})
			return
		}
		runtime.SetTelegram(web.WorkerState{Detail: lang.Msg("tg.stopped")})
	}()

	return worker
}

// startWhatsApp runs the companion device session. Like the Telegram worker it
// keeps its failures to itself: the panel reports them and the rest of the
// add-on carries on.
func startWhatsApp(ctx context.Context, workers *sync.WaitGroup, log *slog.Logger, messenger *whatsapp.Client) {
	workers.Add(1)
	go func() {
		defer workers.Done()

		if err := messenger.Run(ctx); err != nil {
			log.Error("whatsapp session stopped", "error", err)
		}
	}()
}

// startHomeAssistant publishes the MQTT entities. A missing broker only costs
// the entities, so this worker never takes the add-on down either.
func startHomeAssistant(ctx context.Context, workers *sync.WaitGroup, log *slog.Logger, bridge *hass.Bridge) {
	workers.Add(1)
	go func() {
		defer workers.Done()

		if err := bridge.Run(ctx); err != nil {
			log.Error("the home assistant bridge stopped", "error", err)
		}
	}()
}

// notifier forwards WhatsApp session trouble to Telegram. The bot is built
// after the session, so the callback is filled in once it exists.
type notifier struct {
	log *slog.Logger
	t   *lang.Catalog

	mu    sync.Mutex
	send  func(string)
	nudge func()
	last  whatsapp.State
	// alerted records that the current outage has already been reported, so a
	// session that stays down does not repeat itself every check.
	alerted bool
}

// sessionCheckInterval is how often the length of an outage is measured. The
// warning window is hours, so checking every few minutes is precise enough and
// costs nothing.
const sessionCheckInterval = 5 * time.Minute

// watchSession warns once when the session has been unusable for longer than
// the configured window, and again when it comes back. onStatus deliberately
// stays quiet about a session going offline because it almost always returns
// within seconds; this is what notices when it does not.
func (n *notifier) watchSession(ctx context.Context, status func() whatsapp.Status, after time.Duration) {
	if after <= 0 {
		return
	}

	ticker := time.NewTicker(sessionCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n.checkSession(status(), after)
		}
	}
}

// checkSession reports a crossing of the warning window in either direction.
func (n *notifier) checkSession(status whatsapp.Status, after time.Duration) {
	down := time.Duration(0)
	if !status.OfflineSince.IsZero() {
		down = time.Since(status.OfflineSince)
	}
	// A zero window switches the warning off, which the option documents.
	stale := after > 0 && down >= after

	n.mu.Lock()
	send, alerted := n.send, n.alerted
	// Without a Telegram bot there is nobody to tell, so the outage is not
	// marked as reported either: the first message still arrives if one
	// appears later.
	if send != nil {
		n.alerted = stale
	}
	n.mu.Unlock()

	if send == nil || stale == alerted {
		return
	}
	if stale {
		send(n.t.T("notify.offline_long", humanDuration(down)))
		return
	}
	send(n.t.T("notify.back_online"))
}

// clearAlert forgets an outage warning. A session that comes back from being
// unlinked already says so, and one message about it is enough.
func (n *notifier) clearAlert() {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.alerted = false
}

// humanDuration renders how long an outage has lasted. The unit is a symbol so
// that no language needs a plural form of it.
func humanDuration(d time.Duration) string {
	if hours := int(d.Hours()); hours >= 48 {
		return fmt.Sprintf("%d d", hours/24)
	}
	return fmt.Sprintf("%d h", int(d.Hours()))
}

// setSender wires the notifier to the Telegram bot once it exists.
func (n *notifier) setSender(send func(string)) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.send = send
}

// setNudge wires the notifier to the Home Assistant bridge, so the WhatsApp
// entity follows the session instead of the publish interval.
func (n *notifier) setNudge(nudge func()) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.nudge = nudge
}

// onStatus reports the changes worth waking the user for. A session that just
// went offline is not one of them: it reconnects on its own.
func (n *notifier) onStatus(status whatsapp.Status) {
	// The log is English whatever the locale is, so it stays diagnosable.
	n.log.Info("whatsapp session",
		"state", status.State,
		"detail", lang.For(lang.Default).Render(status.Detail),
		"error", status.Err)

	n.mu.Lock()
	previous, send, nudge := n.last, n.send, n.nudge
	n.last = status.State
	n.mu.Unlock()

	if nudge != nil {
		nudge()
	}
	if send == nil || status.State == previous {
		return
	}

	switch status.State {
	case whatsapp.StateNeedsLink:
		if previous == whatsapp.StateLinked || previous == whatsapp.StateOffline {
			send(n.t.T("notify.unlinked", n.t.Render(status.Detail)))
		}
	case whatsapp.StateFailed:
		send(n.t.T("notify.attention", n.t.Render(status.Detail), n.errorText(status)))
	case whatsapp.StateLinked:
		if previous == whatsapp.StateNeedsLink {
			send(n.t.T("notify.relinked"))
			n.clearAlert()
		}
	}
}

// errorText joins the explanation of a failure with whatever WhatsApp itself
// said, which is not ours to translate.
func (n *notifier) errorText(status whatsapp.Status) string {
	hint := n.t.Render(status.ErrHint)
	switch {
	case hint == "":
		return status.Err
	case status.Err == "":
		return hint
	default:
		return hint + "\n" + status.Err
	}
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
		"language", cfg.Locale,
		"timezone", cfg.Timezone,
		"local_time", now.Format(time.RFC3339),
		"rollover_day", cfg.RolloverDay,
		"current_period", current.String(),
		"drive_folder", cfg.DriveFolderName,
	)

	if unknown := cfg.UnknownLocale(); unknown != "" {
		log.Warn("the configured language is not one this add-on speaks, falling back",
			"requested", unknown, "using", cfg.Locale, "available", lang.Locales())
	}

	// The log stays English whatever the locale is: it is what gets pasted
	// into an issue.
	english := lang.For(lang.Default)
	for _, check := range cfg.Checks() {
		name, detail := english.Render(check.Name), english.Render(check.Detail)
		if check.OK {
			log.Debug("setup check passed", "check", name, "detail", detail)
			continue
		}
		log.Warn("setup incomplete", "check", name, "detail", detail)
	}

	if cfg.Ready() {
		log.Info("configuration complete")
	} else {
		log.Warn("configuration incomplete, open the RentReport panel for details")
	}
}
