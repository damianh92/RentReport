// Package mqtt is a minimal MQTT 3.1.1 client: enough to publish retained
// state and to hear the Home Assistant birth message, and nothing more.
//
// A full client library would add dependencies and features the add-on never
// uses. Retained discovery and state topics only need QoS 0, so that is all
// this speaks.
package mqtt

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"
)

// ErrOffline is returned by Publish while the broker is unreachable. The
// caller does not have to queue anything: the state is republished from
// scratch on every reconnect.
var ErrOffline = errors.New("not connected to the broker")

const (
	defaultKeepAlive = 60 * time.Second
	dialTimeout      = 15 * time.Second
	writeTimeout     = 15 * time.Second
	connackTimeout   = 15 * time.Second

	initialBackoff = 2 * time.Second
	maxBackoff     = 2 * time.Minute
	// stableSession is how long a session has to last before a later failure
	// starts backing off from scratch again.
	stableSession = 60 * time.Second
)

// Client keeps one connection to the broker alive.
type Client struct {
	addr     string
	clientID string
	username string
	password string
	useTLS   bool

	keepAlive time.Duration
	will      *Message
	onConnect func()
	onMessage func(Message)
	log       *slog.Logger

	mu       sync.Mutex
	conn     net.Conn
	lastErr  string
	filters  []string
	packetID uint16
}

// Options configures a Client.
type Options struct {
	// Addr is the broker as host:port.
	Addr     string
	ClientID string
	Username string
	Password string
	// TLS wraps the connection, for a broker that asks for it.
	TLS bool
	// KeepAlive is how long the broker may go without hearing from us.
	KeepAlive time.Duration
	// Will is published by the broker when the connection dies unannounced.
	Will *Message
	// OnConnect runs after every successful connection, which is where the
	// caller republishes everything it wants retained.
	OnConnect func()
	// OnMessage receives every subscribed publication.
	OnMessage func(Message)
	Logger    *slog.Logger
}

// New builds a Client. Nothing is dialled until Run is called.
func New(opts Options) *Client {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	keepAlive := opts.KeepAlive
	if keepAlive <= 0 {
		keepAlive = defaultKeepAlive
	}

	return &Client{
		addr:      opts.Addr,
		clientID:  opts.ClientID,
		username:  opts.Username,
		password:  opts.Password,
		useTLS:    opts.TLS,
		keepAlive: keepAlive,
		will:      opts.Will,
		onConnect: opts.OnConnect,
		onMessage: opts.OnMessage,
		log:       log,
	}
}

// Run keeps the connection up until the context is cancelled. A broker that is
// down is not an error: the add-on retries with a growing delay and carries on
// archiving and forwarding receipts in the meantime.
func (c *Client) Run(ctx context.Context) error {
	backoff := initialBackoff

	for {
		if ctx.Err() != nil {
			return nil
		}

		started := time.Now()
		err := c.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(started) >= stableSession {
			backoff = initialBackoff
		}

		if err != nil {
			c.fail(err)
			c.log.Warn("mqtt session ended", "error", err, "retry_in", backoff)
		}
		if !sleep(ctx, backoff) {
			return nil
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// session runs one connection from CONNECT to the first read error.
func (c *Client) session(ctx context.Context) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	sessionCtx, endSession := context.WithCancel(ctx)
	defer endSession()

	// Closing the connection is what unblocks the read below on shutdown.
	go func() {
		<-sessionCtx.Done()
		if ctx.Err() != nil {
			c.sayGoodbye(conn)
		}
		conn.Close()
	}()

	packet, err := encodeConnect(connectOptions{
		ClientID:  c.clientID,
		Username:  c.username,
		Password:  c.password,
		KeepAlive: uint16(c.keepAlive / time.Second),
		Will:      c.will,
	})
	if err != nil {
		return err
	}

	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := conn.Write(packet); err != nil {
		return fmt.Errorf("sending CONNECT: %w", err)
	}

	reader := bufio.NewReaderSize(conn, 2048)
	_ = conn.SetReadDeadline(time.Now().Add(connackTimeout))
	header, body, err := readPacket(reader)
	if err != nil {
		return fmt.Errorf("waiting for CONNACK: %w", err)
	}
	if err := checkConnack(header, body); err != nil {
		return err
	}

	c.attach(conn)
	defer c.detach()
	c.log.Info("mqtt connected", "broker", c.addr)

	if err := c.resubscribe(); err != nil {
		return err
	}
	if c.onConnect != nil {
		// In its own goroutine: it publishes, and publishing takes the same
		// lock this session already holds on the way out.
		go c.onConnect()
	}
	go c.ping(sessionCtx)

	for {
		_ = conn.SetReadDeadline(time.Now().Add(c.keepAlive + c.keepAlive/2))
		header, body, err := readPacket(reader)
		if err != nil {
			return fmt.Errorf("reading from the broker: %w", err)
		}
		c.dispatch(header, body)
	}
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: dialTimeout}

	if !c.useTLS {
		conn, err := dialer.DialContext(ctx, "tcp", c.addr)
		if err != nil {
			return nil, fmt.Errorf("connecting to the broker: %w", err)
		}
		return conn, nil
	}

	host, _, err := net.SplitHostPort(c.addr)
	if err != nil {
		return nil, fmt.Errorf("invalid broker address %q: %w", c.addr, err)
	}
	conn, err := tls.DialWithDialer(dialer, "tcp", c.addr, &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		return nil, fmt.Errorf("connecting to the broker over TLS: %w", err)
	}
	return conn, nil
}

// dispatch handles one packet from the broker.
func (c *Client) dispatch(header byte, body []byte) {
	switch header >> 4 {
	case pktPublish:
		message, err := decodePublish(header, body)
		if err != nil {
			c.log.Warn("could not read a broker message", "error", err)
			return
		}
		if c.onMessage != nil {
			c.onMessage(message)
		}
	case pktPingresp, pktSuback:
		// Nothing to do; receiving them is the point.
	default:
		c.log.Debug("ignoring an mqtt packet", "type", header>>4)
	}
}

// ping keeps the connection alive well inside the keep alive window.
func (c *Client) ping(ctx context.Context) {
	ticker := time.NewTicker(c.keepAlive / 2)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := c.write(encodePingreq()); err != nil {
				return
			}
		}
	}
}

// Publish sends a message, reporting ErrOffline when the broker is not
// reachable.
func (c *Client) Publish(topic string, payload []byte, retain bool) error {
	return c.write(encodePublish(Message{Topic: topic, Payload: payload, Retain: retain}))
}

// Subscribe registers a topic filter. The filters are remembered, so a
// reconnect restores them without the caller doing anything.
func (c *Client) Subscribe(filters ...string) error {
	c.mu.Lock()
	c.filters = append(c.filters, filters...)
	connected := c.conn != nil
	c.mu.Unlock()

	if !connected {
		return nil
	}
	return c.subscribe(filters)
}

func (c *Client) resubscribe() error {
	c.mu.Lock()
	filters := append([]string(nil), c.filters...)
	c.mu.Unlock()

	if len(filters) == 0 {
		return nil
	}
	return c.subscribe(filters)
}

func (c *Client) subscribe(filters []string) error {
	c.mu.Lock()
	c.packetID++
	if c.packetID == 0 {
		c.packetID = 1
	}
	packetID := c.packetID
	c.mu.Unlock()

	return c.write(encodeSubscribe(packetID, filters))
}

// write sends a packet on the current connection. A failed write closes the
// connection so the run loop reconnects instead of limping on.
func (c *Client) write(packet []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn == nil {
		return ErrOffline
	}

	_ = c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := c.conn.Write(packet); err != nil {
		c.lastErr = err.Error()
		c.conn.Close()
		c.conn = nil
		return fmt.Errorf("writing to the broker: %w", err)
	}
	return nil
}

// sayGoodbye tells the broker the disconnection is deliberate, so it does not
// publish the will message on a clean shutdown.
func (c *Client) sayGoodbye(conn net.Conn) {
	// The mutex is what keeps this from interleaving with a publish that is
	// already writing to the same connection.
	c.mu.Lock()
	defer c.mu.Unlock()

	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = conn.Write(encodeDisconnect())
}

func (c *Client) attach(conn net.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.conn = conn
	c.lastErr = ""
}

func (c *Client) detach() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.conn = nil
}

func (c *Client) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.lastErr = err.Error()
}

// Connected reports whether the broker is reachable right now.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.conn != nil
}

// Err returns the reason the last session ended, empty while connected.
func (c *Client) Err() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		return ""
	}
	return c.lastErr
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
