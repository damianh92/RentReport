// Package whatsapp delivers archived receipts from the user's own WhatsApp
// account.
//
// The add-on links as a companion device, exactly like WhatsApp Web, so the
// receipt reaches the landlord from the personal number rather than from a
// business account. The session lives in a SQLite file in /data and survives
// restarts and add-on updates.
package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"rentreport/internal/lang"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	// modernc's driver is pure Go, which keeps the binary CGO free.
	_ "modernc.org/sqlite"

	"rentreport/internal/bot"
)

// State is where the WhatsApp session stands.
type State string

const (
	// StateStarting is the moment before the session store has been opened.
	StateStarting State = "starting"
	// StateNeedsLink means no phone is linked; the panel shows a QR code.
	StateNeedsLink State = "needs link"
	// StateLinked means the session is up and receipts can be sent.
	StateLinked State = "linked"
	// StateOffline means the session exists but the socket is down.
	StateOffline State = "offline"
	// StateFailed means something needs a human.
	StateFailed State = "failed"
)

// Status is a snapshot of the session, rendered on the panel.
type Status struct {
	State State
	// Detail is a short status line, deferred so the panel and Telegram can
	// render it in the configured language.
	Detail lang.Ref
	// ErrHint explains a failure in words the user can act on. Err carries
	// whatever WhatsApp itself said, which is not ours to translate.
	ErrHint lang.Ref
	Err     string
	// QR is the pairing payload to render as a QR code, empty unless the
	// session is waiting to be linked.
	QR          string
	QRExpiresAt time.Time
	// Phone is the linked number, empty until a phone is linked.
	Phone string
	// OfflineSince is when the session last stopped being able to send, zero
	// while it can. A reconnect clears it, so its age is the length of the
	// current outage rather than of every outage.
	OfflineSince time.Time
}

// sameAs compares two snapshots. Status carries deferred messages, which hold
// a slice and so cannot be compared with ==.
func (s Status) sameAs(other Status) bool {
	return s.State == other.State &&
		s.Detail.Equal(other.Detail) &&
		s.ErrHint.Equal(other.ErrHint) &&
		s.Err == other.Err &&
		s.QR == other.QR &&
		s.QRExpiresAt.Equal(other.QRExpiresAt) &&
		s.Phone == other.Phone
}

// Usable reports whether the session can send right now.
func (s Status) Usable() bool { return s.State == StateLinked }

// Linked reports whether a phone is linked, whatever the socket is doing.
func (s Status) Linked() bool {
	return s.State == StateLinked || s.State == StateOffline
}

// Client owns the whatsmeow session.
type Client struct {
	path       string
	deviceName string
	log        *slog.Logger
	onStatus   func(Status)

	// now is the clock, replaceable so tests need not wait out an outage.
	now func() time.Time

	mu        sync.Mutex
	client    *whatsmeow.Client
	container *sqlstore.Container
	runCtx    context.Context
	status    Status
	// recipients caches the JID a phone number resolved to.
	recipients map[string]types.JID
}

// Options configures a Client.
type Options struct {
	// Path is the SQLite file holding the session.
	Path string
	// DeviceName is what the phone shows under Linked devices.
	DeviceName string
	Logger     *slog.Logger
	// OnStatus is called whenever the session state changes.
	OnStatus func(Status)
	// Now replaces the clock in tests.
	Now func() time.Time
}

// New builds a Client. Nothing is opened until Run is called.
func New(opts Options) *Client {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	name := opts.DeviceName
	if name == "" {
		name = "RentReport"
	}

	// This is what the phone lists under Linked devices.
	store.DeviceProps.Os = proto.String(name)

	clock := opts.Now
	if clock == nil {
		clock = time.Now
	}

	return &Client{
		path:       opts.Path,
		deviceName: name,
		log:        log,
		onStatus:   opts.OnStatus,
		now:        clock,
		status:     Status{State: StateStarting, Detail: lang.Msg("wa.not_started")},
		recipients: map[string]types.JID{},
	}
}

// Run opens the session and keeps it alive until the context is cancelled.
func (c *Client) Run(ctx context.Context) error {
	c.publish(func(s *Status) {
		s.State = StateStarting
		s.Detail = lang.Msg("wa.opening_store")
	})

	container, err := sqlstore.New(ctx, "sqlite", dsn(c.path), c.waLogger("db"))
	if err != nil {
		return fmt.Errorf("opening the whatsapp session store: %w", err)
	}
	defer container.Close()

	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		return fmt.Errorf("reading the whatsapp session: %w", err)
	}

	client := whatsmeow.NewClient(device, c.waLogger("wa"))
	client.AddEventHandler(c.handleEvent)

	c.mu.Lock()
	c.client = client
	c.container = container
	c.runCtx = ctx
	c.mu.Unlock()

	if client.Store.ID == nil {
		c.log.Info("no whatsapp session yet, waiting to be linked")
		if err := c.startPairing(); err != nil {
			c.log.Error("starting the whatsapp pairing failed", "error", err)
			c.publish(func(s *Status) {
				s.State = StateFailed
				s.Detail = lang.Msg("wa.link_failed")
				s.Err = err.Error()
			})
		}
	} else {
		c.publish(func(s *Status) {
			s.State = StateOffline
			s.Detail = lang.Msg("wa.connecting")
			s.Phone = client.Store.ID.User
		})
		if err := client.Connect(); err != nil {
			// whatsmeow reconnects on its own, so this is not fatal.
			c.log.Warn("connecting to whatsapp failed", "error", err)
			c.publish(func(s *Status) {
				s.State = StateOffline
				s.Detail = lang.Msg("wa.reconnecting")
				s.Err = err.Error()
			})
		}
	}

	go c.watch(ctx)

	<-ctx.Done()

	client.Disconnect()
	c.log.Info("whatsapp session closed")
	return nil
}

// Available reports whether a receipt can be sent right now.
func (c *Client) Available() bool {
	client := c.current()
	return client != nil && client.IsLoggedIn() && client.IsConnected()
}

// Reason explains an unavailable session in words the user can act on.
func (c *Client) Reason() lang.Ref {
	status := c.Status()

	switch {
	case c.current() == nil:
		return lang.Msg("stage.whatsapp.starting")
	case !status.Linked():
		return lang.Msg("stage.whatsapp.not_linked")
	case !c.Available():
		return lang.Msg("stage.whatsapp.offline")
	default:
		return lang.Ref{}
	}
}

// Status returns the current session snapshot.
func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.status
}

// Link starts a new pairing. It is what the panel button and /link call.
func (c *Client) Link() error {
	client := c.current()
	if client == nil {
		return errors.New("the WhatsApp session is still starting, try again in a moment")
	}
	if client.Store.ID != nil {
		return errors.New("a phone is already linked; unlink it first")
	}
	return c.startPairing()
}

// Unlink logs the companion device out, so another phone can be linked.
func (c *Client) Unlink(ctx context.Context) error {
	client := c.current()
	if client == nil {
		return errors.New("the WhatsApp session is still starting")
	}
	if client.Store.ID == nil {
		return errors.New("no phone is linked")
	}

	if err := client.Logout(ctx); err != nil {
		return fmt.Errorf("logging out of whatsapp: %w", err)
	}

	c.forgetRecipients()
	c.publish(func(s *Status) {
		s.State = StateNeedsLink
		s.Detail = lang.Msg("wa.unlinked")
		s.Phone = ""
		s.QR = ""
		s.Err = ""
	})
	c.log.Info("whatsapp session unlinked")

	// Without a new pairing the panel would have nothing to show.
	if err := c.startPairing(); err != nil {
		c.log.Warn("could not start a new pairing after unlinking", "error", err)
	}
	return nil
}

// Send delivers a receipt to the recipient.
func (c *Client) Send(ctx context.Context, recipient, caption string, attachment bot.Attachment) error {
	client := c.current()
	if client == nil || !client.IsLoggedIn() {
		// The reason is shown to the user, so it travels as a message rather
		// than as a sentence baked in English.
		return &lang.Error{Ref: c.Reason()}
	}

	jid, err := c.resolve(ctx, client, recipient)
	if err != nil {
		return err
	}

	message, err := buildMessage(ctx, client, caption, attachment)
	if err != nil {
		return err
	}

	sent, err := client.SendMessage(ctx, jid, message)
	if err != nil {
		return fmt.Errorf("sending the receipt over whatsapp: %w", err)
	}

	c.log.Info("receipt sent over whatsapp",
		"recipient", jid.String(), "message_id", sent.ID, "file_name", attachment.FileName)
	return nil
}

// ---------------------------------------------------------------------------
// Pairing
// ---------------------------------------------------------------------------

// startPairing asks WhatsApp for a QR code and publishes each one as it
// arrives. Codes rotate every few seconds until the phone scans one.
func (c *Client) startPairing() error {
	c.mu.Lock()
	client, ctx := c.client, c.runCtx
	c.mu.Unlock()

	if client == nil || ctx == nil {
		return errors.New("the WhatsApp session is still starting")
	}

	// A pairing channel can only be opened while disconnected.
	client.Disconnect()

	codes, err := client.GetQRChannel(ctx)
	if err != nil {
		return fmt.Errorf("requesting a pairing code: %w", err)
	}
	if err := client.Connect(); err != nil {
		return fmt.Errorf("connecting to whatsapp: %w", err)
	}

	go c.consumeCodes(codes)
	return nil
}

// consumeCodes turns the pairing channel into panel state.
func (c *Client) consumeCodes(codes <-chan whatsmeow.QRChannelItem) {
	for item := range codes {
		switch item.Event {
		case "code":
			c.publish(func(s *Status) {
				s.State = StateNeedsLink
				s.Detail = lang.Msg("wa.scan_qr")
				s.QR = item.Code
				s.QRExpiresAt = time.Now().Add(item.Timeout)
				s.Err = ""
			})

		case "success":
			c.publish(func(s *Status) {
				s.State = StateLinked
				s.Detail = lang.Msg("wa.linked")
				s.QR = ""
				s.QRExpiresAt = time.Time{}
				s.Err = ""
			})
			c.log.Info("whatsapp linked")

		case "timeout":
			c.publish(func(s *Status) {
				s.State = StateNeedsLink
				s.Detail = lang.Msg("wa.qr_expired")
				s.QR = ""
				s.QRExpiresAt = time.Time{}
			})

		default:
			detail := item.Event
			if item.Error != nil {
				detail = item.Error.Error()
			}
			c.log.Warn("whatsapp pairing failed", "event", item.Event, "detail", detail)
			c.publish(func(s *Status) {
				s.State = StateNeedsLink
				s.Detail = lang.Msg("wa.link_not_completed")
				s.QR = ""
				s.QRExpiresAt = time.Time{}
				s.Err = detail
			})
		}
	}
}

// handleEvent keeps the published status in step with the socket.
func (c *Client) handleEvent(raw any) {
	switch event := raw.(type) {
	case *events.Connected:
		client := c.current()
		phone := ""
		if client != nil && client.Store.ID != nil {
			phone = client.Store.ID.User
		}
		c.publish(func(s *Status) {
			s.State = StateLinked
			s.Detail = lang.Msg("wa.connected")
			s.Phone = phone
			s.QR = ""
			s.Err = ""
		})

	case *events.Disconnected:
		c.publish(func(s *Status) {
			if s.State == StateNeedsLink {
				return
			}
			s.State = StateOffline
			s.Detail = lang.Msg("wa.offline")
		})

	case *events.LoggedOut:
		c.forgetRecipients()
		c.publish(func(s *Status) {
			s.State = StateNeedsLink
			s.Detail = lang.Msg("wa.phone_unlinked")
			s.Phone = ""
			s.QR = ""
			s.ErrHint = lang.Msg("wa.err.logged_out", event.Reason.String())
		})
		c.log.Warn("whatsapp logged the add-on out", "reason", event.Reason.String())

		// The session is gone; offer a new QR code straight away.
		if err := c.startPairing(); err != nil {
			c.log.Warn("could not start a new pairing", "error", err)
		}

	case *events.StreamReplaced:
		c.publish(func(s *Status) {
			s.State = StateFailed
			s.Detail = lang.Msg("wa.replaced")
			s.ErrHint = lang.Msg("wa.err.replaced")
		})

	case *events.ClientOutdated:
		c.publish(func(s *Status) {
			s.State = StateFailed
			s.Detail = lang.Msg("wa.outdated")
			s.ErrHint = lang.Msg("wa.err.outdated")
		})

	case *events.TemporaryBan:
		c.publish(func(s *Status) {
			s.State = StateFailed
			s.Detail = lang.Msg("wa.banned")
			s.Err = event.String()
		})
	}
}

// ---------------------------------------------------------------------------
// Messages
// ---------------------------------------------------------------------------

// buildMessage uploads the receipt and wraps it in the right message type.
// Images travel as photos with a preview; everything else as a document, which
// is also where an image the add-on cannot decode ends up.
func buildMessage(ctx context.Context, client *whatsmeow.Client, caption string, attachment bot.Attachment) (*waE2E.Message, error) {
	if attachment.Kind == bot.KindImage {
		if media, ok := prepareImage(attachment.Data, attachment.MIMEType); ok {
			upload, err := client.Upload(ctx, media.Data, whatsmeow.MediaImage)
			if err != nil {
				return nil, fmt.Errorf("uploading the receipt to whatsapp: %w", err)
			}
			return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
				URL:           proto.String(upload.URL),
				DirectPath:    proto.String(upload.DirectPath),
				MediaKey:      upload.MediaKey,
				FileEncSHA256: upload.FileEncSHA256,
				FileSHA256:    upload.FileSHA256,
				FileLength:    proto.Uint64(upload.FileLength),
				Mimetype:      proto.String(media.MIMEType),
				Caption:       proto.String(caption),
				Width:         proto.Uint32(uint32(media.Width)),
				Height:        proto.Uint32(uint32(media.Height)),
				JPEGThumbnail: media.Thumbnail,
			}}, nil
		}
	}

	upload, err := client.Upload(ctx, attachment.Data, whatsmeow.MediaDocument)
	if err != nil {
		return nil, fmt.Errorf("uploading the receipt to whatsapp: %w", err)
	}

	mimeType := attachment.MIMEType
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
		URL:           proto.String(upload.URL),
		DirectPath:    proto.String(upload.DirectPath),
		MediaKey:      upload.MediaKey,
		FileEncSHA256: upload.FileEncSHA256,
		FileSHA256:    upload.FileSHA256,
		FileLength:    proto.Uint64(upload.FileLength),
		Mimetype:      proto.String(mimeType),
		FileName:      proto.String(attachment.FileName),
		Title:         proto.String(attachment.FileName),
		Caption:       proto.String(caption),
	}}, nil
}

// resolve turns the configured phone number into the JID to send to.
func (c *Client) resolve(ctx context.Context, client *whatsmeow.Client, recipient string) (types.JID, error) {
	digits, err := normalizeNumber(recipient)
	if err != nil {
		return types.JID{}, err
	}

	c.mu.Lock()
	cached, ok := c.recipients[digits]
	c.mu.Unlock()
	if ok {
		return cached, nil
	}

	jid := types.NewJID(digits, types.DefaultUserServer)

	responses, err := client.IsOnWhatsApp(ctx, []string{"+" + digits})
	switch {
	case err != nil:
		// Not knowing is no reason to refuse to send.
		c.log.Warn("could not check the recipient on whatsapp", "error", err)
	case len(responses) == 0:
		c.log.Warn("whatsapp said nothing about the recipient", "number", "+"+digits)
	case !responses[0].IsIn:
		return types.JID{}, fmt.Errorf("+%s is not a WhatsApp user; check whatsapp_recipient", digits)
	default:
		jid = responses[0].JID
	}

	c.mu.Lock()
	c.recipients[digits] = jid
	c.mu.Unlock()

	return jid, nil
}

var digitsPattern = regexp.MustCompile(`[^0-9]`)

// normalizeNumber strips the formatting people write phone numbers with.
func normalizeNumber(recipient string) (string, error) {
	digits := digitsPattern.ReplaceAllString(recipient, "")
	if len(digits) < 8 || len(digits) > 15 {
		return "", fmt.Errorf("%q is not a phone number in international format, for example +5491122334455", recipient)
	}
	return digits, nil
}

// ---------------------------------------------------------------------------
// Plumbing
// ---------------------------------------------------------------------------

func (c *Client) current() *whatsmeow.Client {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.client
}

func (c *Client) forgetRecipients() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.recipients = map[string]types.JID{}
}

// publish applies a change to the status and hands the result to the listener.
func (c *Client) publish(change func(*Status)) {
	c.mu.Lock()
	before := c.status
	change(&c.status)
	// OfflineSince is bookkeeping rather than something a caller sets, so it
	// is maintained in one place. It marks when the session stopped being
	// able to send, which is what tells a two second reconnect apart from an
	// outage worth warning about.
	if c.status.Usable() {
		c.status.OfflineSince = time.Time{}
	} else if c.status.OfflineSince.IsZero() {
		c.status.OfflineSince = c.now()
	}
	after := c.status
	listener := c.onStatus
	c.mu.Unlock()

	if listener != nil && !after.sameAs(before) {
		listener(after)
	}
}

// watchInterval is how often the watchdog looks at the socket, and
// reconnectAfter how long whatsmeow is left to retry on its own first.
// whatsmeow reconnects within seconds dozens of times a day and needs no
// help; the watchdog is the net for the times it never gets there, such as a
// Connect that failed before the network was up, or a backoff grown longer
// than the outage it was waiting out.
const (
	watchInterval  = 2 * time.Minute
	reconnectAfter = 5 * time.Minute
)

// watch forces a reconnect once the session has been down long enough that
// whatsmeow is plainly not recovering by itself.
func (c *Client) watch(ctx context.Context) {
	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.reconnectIfStuck()
		}
	}
}

// stuck reports whether the outage has run long enough that whatsmeow is
// plainly not getting out of it on its own.
func (c *Client) stuck() bool {
	down := c.Status().OfflineSince
	return !down.IsZero() && c.now().Sub(down) >= reconnectAfter
}

func (c *Client) reconnectIfStuck() {
	client := c.current()
	// A cleared store means no phone is linked, so there is nothing to
	// reconnect to: that wait is for a QR code, not for the socket.
	if client == nil || client.Store.ID == nil || client.IsConnected() || !c.stuck() {
		return
	}

	c.log.Warn("the whatsapp socket is still down, forcing a reconnect",
		"offline_for", c.now().Sub(c.Status().OfflineSince).Round(time.Second))

	// Disconnecting first is what makes the retry count: whatsmeow treats
	// Connect on a half open socket as a no-op.
	client.Disconnect()
	if err := client.Connect(); err != nil {
		c.log.Warn("forcing a whatsapp reconnect failed", "error", err)
	}
}

// dsn builds the SQLite connection string. Foreign keys are what whatsmeow
// relies on to clean up a session, and the busy timeout covers the moment a
// send overlaps a session write.
func dsn(path string) string {
	return "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)"
}

// waLogger adapts whatsmeow's logger to slog. whatsmeow is chatty at info
// level, so its info lines land on debug.
func (c *Client) waLogger(module string) waLog.Logger {
	return slogAdapter{log: c.log.With("module", module)}
}

type slogAdapter struct {
	log *slog.Logger
}

func (a slogAdapter) Errorf(msg string, args ...any) { a.log.Error(format(msg, args)) }
func (a slogAdapter) Warnf(msg string, args ...any)  { a.log.Warn(format(msg, args)) }
func (a slogAdapter) Infof(msg string, args ...any)  { a.log.Debug(format(msg, args)) }
func (a slogAdapter) Debugf(msg string, args ...any) { a.log.Debug(format(msg, args)) }

func (a slogAdapter) Sub(module string) waLog.Logger {
	return slogAdapter{log: a.log.With("submodule", module)}
}

func format(msg string, args []any) string {
	if len(args) == 0 {
		return msg
	}
	return strings.TrimSpace(fmt.Sprintf(msg, args...))
}

// Compile time guards: the client must satisfy the pipeline stage.
var (
	_ bot.Messenger = (*Client)(nil)
	_ bot.Reasoner  = (*Client)(nil)
)
