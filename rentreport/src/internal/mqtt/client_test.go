package mqtt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAPublishReachesTheBroker(t *testing.T) {
	broker := startBroker(t)
	client := runClient(t, Options{Addr: broker.addr(), ClientID: "rentreport"})
	waitFor(t, "the client to connect", client.Connected)

	if err := client.Publish("rentreport/state", []byte(`{"status":"ready"}`), true); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	waitFor(t, "the publication to arrive", func() bool { return len(broker.published()) > 0 })

	got := broker.published()[0]
	if got.Topic != "rentreport/state" {
		t.Errorf("topic = %q, want rentreport/state", got.Topic)
	}
	if string(got.Payload) != `{"status":"ready"}` {
		t.Errorf("payload = %q", got.Payload)
	}
	if !got.Retain {
		t.Error("the message was not retained, so Home Assistant would lose the entities on restart")
	}
}

func TestTheWillTellsTheBrokerWeDied(t *testing.T) {
	broker := startBroker(t)
	client := runClient(t, Options{
		Addr:     broker.addr(),
		ClientID: "rentreport",
		Username: "addons",
		Password: "s3cret",
		Will:     &Message{Topic: "rentreport/availability", Payload: []byte("offline"), Retain: true},
	})
	waitFor(t, "the client to connect", client.Connected)

	connect := broker.lastConnect()
	if connect.willTopic != "rentreport/availability" || string(connect.willPayload) != "offline" {
		t.Errorf("will = %q %q", connect.willTopic, connect.willPayload)
	}
	if connect.flags&flagWillRetain == 0 {
		t.Error("the will is not retained, so the entities would stay available after a crash")
	}
	if connect.username != "addons" || connect.password != "s3cret" {
		t.Errorf("credentials = %q %q", connect.username, connect.password)
	}
	if connect.clientID != "rentreport" {
		t.Errorf("client ID = %q", connect.clientID)
	}
}

func TestSubscriptionsSurviveAReconnect(t *testing.T) {
	broker := startBroker(t)
	client := runClient(t, Options{Addr: broker.addr(), ClientID: "rentreport"})
	waitFor(t, "the client to connect", client.Connected)

	if err := client.Subscribe("homeassistant/status"); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	waitFor(t, "the subscription to arrive", func() bool { return len(broker.subscriptions()) == 1 })

	broker.dropConnections()
	waitFor(t, "the client to reconnect", func() bool { return len(broker.subscriptions()) == 2 })

	for _, filter := range broker.subscriptions() {
		if filter != "homeassistant/status" {
			t.Errorf("subscribed to %q", filter)
		}
	}
}

func TestABrokerMessageReachesTheHandler(t *testing.T) {
	broker := startBroker(t)

	received := make(chan Message, 1)
	client := runClient(t, Options{
		Addr:      broker.addr(),
		ClientID:  "rentreport",
		OnMessage: func(m Message) { received <- m },
	})
	waitFor(t, "the client to connect", client.Connected)

	broker.send(Message{Topic: "homeassistant/status", Payload: []byte("online")})

	select {
	case message := <-received:
		if message.Topic != "homeassistant/status" || string(message.Payload) != "online" {
			t.Errorf("message = %q %q", message.Topic, message.Payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the birth message never reached the handler")
	}
}

func TestOnConnectRunsOnEveryConnection(t *testing.T) {
	broker := startBroker(t)

	var mu sync.Mutex
	connects := 0
	client := runClient(t, Options{
		Addr:     broker.addr(),
		ClientID: "rentreport",
		OnConnect: func() {
			mu.Lock()
			defer mu.Unlock()
			connects++
		},
	})
	waitFor(t, "the first connection", client.Connected)
	broker.dropConnections()

	waitFor(t, "the callback to run twice", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return connects >= 2
	})
}

func TestPublishingWhileOfflineIsReportedNotQueued(t *testing.T) {
	client := New(Options{Addr: "127.0.0.1:1", ClientID: "rentreport", Logger: discardLogger()})

	if err := client.Publish("rentreport/state", []byte("{}"), true); !errors.Is(err, ErrOffline) {
		t.Fatalf("Publish error = %v, want ErrOffline", err)
	}
}

func TestARefusedConnectionIsExplained(t *testing.T) {
	broker := startBroker(t)
	broker.refuse(4)

	client := runClient(t, Options{Addr: broker.addr(), ClientID: "rentreport"})

	waitFor(t, "the refusal to be recorded", func() bool { return client.Err() != "" })
	if got := client.Err(); !strings.Contains(got, "bad user name or password") {
		t.Errorf("Err() = %q, want the broker reason", got)
	}
}

func TestRemainingLengthRoundTrips(t *testing.T) {
	for _, length := range []int{0, 1, 127, 128, 16383, 16384, 200000} {
		encoded := appendLength(nil, length)
		reader := bufio.NewReader(bytes.NewReader(encoded))

		got, err := readLength(reader)
		if err != nil {
			t.Fatalf("readLength(%d): %v", length, err)
		}
		if got != length {
			t.Errorf("readLength = %d, want %d", got, length)
		}
	}
}

// ---------------------------------------------------------------------------
// A broker that speaks just enough MQTT to answer the client.
// ---------------------------------------------------------------------------

type connectRecord struct {
	clientID    string
	flags       byte
	username    string
	password    string
	willTopic   string
	willPayload []byte
}

type fakeBroker struct {
	t        *testing.T
	listener net.Listener

	mu       sync.Mutex
	connects []connectRecord
	messages []Message
	subs     []string
	conns    []net.Conn
	code     byte
}

func startBroker(t *testing.T) *fakeBroker {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listening: %v", err)
	}
	broker := &fakeBroker{t: t, listener: listener}
	t.Cleanup(func() {
		listener.Close()
		broker.dropConnections()
	})

	go broker.accept()
	return broker
}

func (b *fakeBroker) addr() string { return b.listener.Addr().String() }

func (b *fakeBroker) refuse(code byte) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.code = code
}

func (b *fakeBroker) accept() {
	for {
		conn, err := b.listener.Accept()
		if err != nil {
			return
		}
		go b.serve(conn)
	}
}

func (b *fakeBroker) serve(conn net.Conn) {
	defer conn.Close()

	reader := bufio.NewReader(conn)
	header, body, err := readPacket(reader)
	if err != nil || header>>4 != pktConnect {
		return
	}

	record, err := parseConnect(body)
	if err != nil {
		return
	}

	b.mu.Lock()
	b.connects = append(b.connects, record)
	code := b.code
	if code == 0 {
		b.conns = append(b.conns, conn)
	}
	b.mu.Unlock()

	if _, err := conn.Write(encode(pktConnack<<4, []byte{0, code})); err != nil || code != 0 {
		return
	}

	for {
		header, body, err := readPacket(reader)
		if err != nil {
			return
		}

		switch header >> 4 {
		case pktPublish:
			message, err := decodePublish(header, body)
			if err != nil {
				return
			}
			b.mu.Lock()
			b.messages = append(b.messages, message)
			b.mu.Unlock()
		case pktSubscribe:
			filters, packetID := parseSubscribe(body)
			b.mu.Lock()
			b.subs = append(b.subs, filters...)
			b.mu.Unlock()
			acks := make([]byte, 0, len(filters))
			for range filters {
				acks = append(acks, 0)
			}
			_, _ = conn.Write(encode(pktSuback<<4, append(appendUint16(nil, packetID), acks...)))
		case pktPingreq:
			_, _ = conn.Write(encode(pktPingresp<<4, nil))
		case pktDisconnect:
			return
		}
	}
}

// send pushes a publication to every connected client.
func (b *fakeBroker) send(message Message) {
	b.mu.Lock()
	defer b.mu.Unlock()

	for _, conn := range b.conns {
		_, _ = conn.Write(encodePublish(message))
	}
}

func (b *fakeBroker) dropConnections() {
	b.mu.Lock()
	conns := b.conns
	b.conns = nil
	b.mu.Unlock()

	for _, conn := range conns {
		conn.Close()
	}
}

func (b *fakeBroker) published() []Message {
	b.mu.Lock()
	defer b.mu.Unlock()

	return append([]Message(nil), b.messages...)
}

func (b *fakeBroker) subscriptions() []string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return append([]string(nil), b.subs...)
}

func (b *fakeBroker) lastConnect() connectRecord {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.connects) == 0 {
		b.t.Fatal("no client ever connected")
	}
	return b.connects[len(b.connects)-1]
}

func parseConnect(body []byte) (connectRecord, error) {
	name, rest, err := readString(body)
	if err != nil || name != "MQTT" {
		return connectRecord{}, errors.New("not a CONNECT")
	}
	if len(rest) < 4 {
		return connectRecord{}, errors.New("truncated CONNECT")
	}

	record := connectRecord{flags: rest[1]}
	rest = rest[4:] // level, flags, keep alive

	if record.clientID, rest, err = readString(rest); err != nil {
		return connectRecord{}, err
	}
	if record.flags&flagWill != 0 {
		if record.willTopic, rest, err = readString(rest); err != nil {
			return connectRecord{}, err
		}
		var payload string
		if payload, rest, err = readString(rest); err != nil {
			return connectRecord{}, err
		}
		record.willPayload = []byte(payload)
	}
	if record.flags&flagUsername != 0 {
		if record.username, rest, err = readString(rest); err != nil {
			return connectRecord{}, err
		}
	}
	if record.flags&flagPassword != 0 {
		if record.password, _, err = readString(rest); err != nil {
			return connectRecord{}, err
		}
	}
	return record, nil
}

func parseSubscribe(body []byte) ([]string, uint16) {
	if len(body) < 2 {
		return nil, 0
	}
	packetID := uint16(body[0])<<8 | uint16(body[1])

	var filters []string
	rest := body[2:]
	for len(rest) > 0 {
		filter, remainder, err := readString(rest)
		if err != nil || len(remainder) == 0 {
			break
		}
		filters = append(filters, filter)
		rest = remainder[1:]
	}
	return filters, packetID
}

// ---------------------------------------------------------------------------

func runClient(t *testing.T, opts Options) *Client {
	t.Helper()

	if opts.Logger == nil {
		opts.Logger = discardLogger()
	}
	client := New(opts)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := client.Run(ctx); err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return client
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// discardLogger keeps the retry chatter of the tests out of the output.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
