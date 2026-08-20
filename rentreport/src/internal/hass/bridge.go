package hass

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"rentreport/internal/config"
	"rentreport/internal/lang"
	"rentreport/internal/mqtt"
	"rentreport/internal/store"
	"rentreport/internal/whatsapp"
)

const (
	// publishInterval is how often the document is rebuilt. Nothing is sent
	// unless it actually changed, so a quiet add-on is quiet on the broker
	// too; the interval only bounds how late a change can show up.
	publishInterval = 15 * time.Second
	// brokerRetry is how long to wait before asking for the broker again. A
	// broker installed after the add-on is picked up on its own.
	brokerRetry = 5 * time.Minute

	clientID  = "rentreport"
	keepAlive = 60 * time.Second
)

// Stage is a pipeline stage that can report whether it is usable and why not.
type Stage interface {
	Available() bool
	Reason() lang.Ref
}

// Session is the WhatsApp side of the report.
type Session interface {
	Stage
	Status() whatsapp.Status
}

// Status is what the panel shows about the Home Assistant entities.
type Status struct {
	// Enabled is false when the entities are switched off in the options.
	Enabled   bool
	Connected bool
	Broker    string
	// Detail is a short status line, rendered by whoever displays it.
	Detail      lang.Ref
	Err         string
	Entities    int
	LastPublish time.Time
}

// Bridge publishes the add-on state to Home Assistant over MQTT.
type Bridge struct {
	cfg      *config.Config
	t        *lang.Catalog
	store    *store.Store
	drive    Stage
	session  Session
	manual   Broker
	version  string
	interval time.Duration
	log      *slog.Logger
	now      func() time.Time

	// nudge asks for an immediate publication after something happened.
	nudge chan struct{}

	mu      sync.Mutex
	client  *mqtt.Client
	status  Status
	lastDoc []byte

	// speech serialises announce and goodbye, and gone stops an announcement
	// that arrives too late. Home Assistant can restart at the moment the
	// add-on is stopping, and the offline message has to be the last word:
	// an announcement landing after it would leave the entities looking
	// available with nothing behind them.
	speech sync.Mutex
	gone   bool
}

// Options configures a Bridge.
type Options struct {
	Config *config.Config
	Store  *store.Store
	Drive  Stage
	// Session may be nil when WhatsApp is not running.
	Session Session
	// Broker overrides the one Home Assistant hands out, for an external
	// broker or for running outside Home Assistant.
	Broker  Broker
	Version string
	Logger  *slog.Logger
	// Interval and Now are overridable so tests do not have to wait.
	Interval time.Duration
	Now      func() time.Time
}

// New builds a Bridge. Nothing is published until Run is called.
func New(opts Options) *Bridge {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = publishInterval
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}

	return &Bridge{
		cfg:      opts.Config,
		t:        opts.Config.Lang(),
		store:    opts.Store,
		drive:    opts.Drive,
		session:  opts.Session,
		manual:   opts.Broker,
		version:  opts.Version,
		interval: interval,
		log:      log,
		now:      now,
		nudge:    make(chan struct{}, 1),
		status:   Status{Detail: lang.Msg("mqtt.not_started")},
	}
}

// Run publishes the entities and keeps them up to date until the context is
// cancelled. A missing or unreachable broker is never fatal: the entities are
// a convenience, the receipt pipeline does not depend on them.
func (b *Bridge) Run(ctx context.Context) error {
	if !b.cfg.MQTTEnabled {
		b.log.Info("home assistant entities are disabled in the options")
		b.update(func(s *Status) {
			s.Enabled = false
			s.Detail = lang.Msg("mqtt.disabled")
		})
		return nil
	}

	broker, ok := b.waitForBroker(ctx)
	if !ok {
		return nil
	}

	client := mqtt.New(mqtt.Options{
		Addr:      broker.Addr(),
		ClientID:  clientID,
		Username:  broker.Username,
		Password:  broker.Password,
		TLS:       broker.SSL,
		KeepAlive: keepAlive,
		// The broker publishes this if the add-on dies without saying
		// goodbye, which is what turns the entities unavailable.
		Will: &mqtt.Message{
			Topic:   availabilityTopic,
			Payload: []byte(payloadOffline),
			Retain:  true,
		},
		OnConnect: b.announce,
		OnMessage: b.onMessage,
		Logger:    b.log,
	})

	b.mu.Lock()
	b.client = client
	b.mu.Unlock()

	// Home Assistant announces a restart here; the entities are published
	// again when it does.
	if err := client.Subscribe(birthTopic); err != nil {
		b.log.Warn("subscribing to the home assistant birth message failed", "error", err)
	}

	// The client outlives the loop by a moment, so the entities can be marked
	// unavailable before the socket closes.
	clientCtx, stopClient := context.WithCancel(context.Background())
	defer stopClient()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()

		if err := client.Run(clientCtx); err != nil {
			b.log.Error("the mqtt client stopped", "error", err)
		}
	}()

	b.loop(ctx)

	b.goodbye()
	stopClient()
	wg.Wait()

	b.update(func(s *Status) {
		s.Connected = false
		s.Detail = lang.Msg("mqtt.stopped")
	})
	return nil
}

// Nudge asks for an immediate publication, which is how a receipt that has
// just been archived shows up in Home Assistant without waiting for the tick.
func (b *Bridge) Nudge() {
	select {
	case b.nudge <- struct{}{}:
	default:
	}
}

// Status returns what the panel shows about the integration.
func (b *Bridge) Status() Status {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.status
}

// waitForBroker resolves the broker, retrying until there is one. Reporting
// false means the add-on is shutting down.
func (b *Bridge) waitForBroker(ctx context.Context) (Broker, bool) {
	announced := false

	for {
		broker, err := FindBroker(ctx, b.manual)
		if err == nil {
			b.log.Info("mqtt broker resolved", "broker", broker.String())
			b.update(func(s *Status) {
				s.Enabled = true
				s.Broker = broker.String()
				s.Detail = lang.Msg("mqtt.connecting")
				s.Err = ""
			})
			return broker, true
		}
		if ctx.Err() != nil {
			return Broker{}, false
		}

		if !announced {
			b.log.Warn("the home assistant entities stay off", "error", err)
			announced = true
		} else {
			b.log.Debug("still no mqtt broker", "error", err)
		}
		b.update(func(s *Status) {
			s.Enabled = true
			s.Detail = lang.Msg("mqtt.waiting")
			s.Err = err.Error()
		})

		if !sleep(ctx, brokerRetry) {
			return Broker{}, false
		}
	}
}

// loop republishes the state whenever it changes.
func (b *Bridge) loop(ctx context.Context) {
	ticker := time.NewTicker(b.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-b.nudge:
		}
		b.publishState(false)
	}
}

// announce publishes the entity definitions and the current state. It runs on
// every connection, so a broker that lost its retained messages, or a Home
// Assistant that was reinstalled, recovers on its own.
func (b *Bridge) announce() {
	b.speech.Lock()
	defer b.speech.Unlock()

	client := b.current()
	if client == nil || b.gone {
		return
	}

	messages, err := discoveryMessages(b.t, b.version)
	if err != nil {
		b.log.Error("building the entity definitions failed", "error", err)
		return
	}

	for _, message := range messages {
		if err := client.Publish(message.Topic, message.Payload, true); err != nil {
			b.log.Warn("publishing an entity definition failed", "topic", message.Topic, "error", err)
			return
		}
	}
	if err := client.Publish(availabilityTopic, []byte(payloadOnline), true); err != nil {
		b.log.Warn("marking the entities available failed", "error", err)
		return
	}

	b.update(func(s *Status) {
		s.Connected = true
		s.Detail = lang.Msg("mqtt.connected")
		s.Entities = len(messages)
		s.Err = ""
	})
	b.publishState(true)

	b.log.Info("home assistant entities published", "entities", len(messages), "broker", b.Status().Broker)
}

// onMessage reacts to the Home Assistant birth message.
func (b *Bridge) onMessage(message mqtt.Message) {
	if message.Topic != birthTopic || string(message.Payload) != payloadOnline {
		return
	}

	b.log.Info("home assistant restarted, publishing the entities again")
	// Not inline: this runs on the read loop, and announcing publishes.
	go b.announce()
}

// publishState sends the state document when it differs from the last one, or
// always when force is set.
func (b *Bridge) publishState(force bool) {
	client := b.current()
	if client == nil {
		return
	}
	if !b.refresh(client) {
		return
	}

	payload, err := json.Marshal(b.report(b.now()))
	if err != nil {
		b.log.Error("encoding the home assistant state failed", "error", err)
		return
	}

	b.mu.Lock()
	unchanged := !force && bytes.Equal(payload, b.lastDoc)
	b.mu.Unlock()
	if unchanged {
		return
	}

	if err := client.Publish(stateTopic, payload, true); err != nil {
		if !errors.Is(err, mqtt.ErrOffline) {
			b.log.Warn("publishing the home assistant state failed", "error", err)
		}
		// Forget what was sent, so the next connection republishes it.
		b.mu.Lock()
		b.lastDoc = nil
		b.mu.Unlock()
		return
	}

	b.mu.Lock()
	b.lastDoc = payload
	b.status.LastPublish = b.now()
	b.mu.Unlock()
}

// goodbye marks the entities unavailable on a clean stop, instead of leaving
// that to the will message.
func (b *Bridge) goodbye() {
	b.speech.Lock()
	defer b.speech.Unlock()

	b.gone = true

	client := b.current()
	if client == nil || !client.Connected() {
		return
	}

	if err := client.Publish(availabilityTopic, []byte(payloadOffline), true); err != nil {
		b.log.Debug("marking the entities unavailable failed", "error", err)
	}
}

// refresh copies the connection state onto the panel status and reports
// whether the broker is reachable.
func (b *Bridge) refresh(client *mqtt.Client) bool {
	connected, reason := client.Connected(), client.Err()

	b.mu.Lock()
	defer b.mu.Unlock()

	b.status.Connected = connected
	b.status.Err = reason
	if connected {
		b.status.Detail = lang.Msg("mqtt.connected")
	} else {
		b.status.Detail = lang.Msg("mqtt.reconnecting")
	}
	return connected
}

func (b *Bridge) current() *mqtt.Client {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.client
}

func (b *Bridge) update(change func(*Status)) {
	b.mu.Lock()
	defer b.mu.Unlock()

	change(&b.status)
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
