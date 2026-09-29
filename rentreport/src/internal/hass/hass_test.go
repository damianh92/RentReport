package hass

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"rentreport/internal/config"
	"rentreport/internal/store"
	"rentreport/internal/whatsapp"

	"rentreport/internal/lang"
)

// ---------------------------------------------------------------------------
// Broker discovery
// ---------------------------------------------------------------------------

func TestTheSupervisorHandsOutTheBroker(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer super-secret" {
			t.Errorf("Authorization = %q", got)
		}
		if r.URL.Path != "/services/mqtt" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"result":"ok","data":{"host":"core-mosquitto","port":1883,"ssl":false,"username":"addons","password":"broker-pass","protocol":"3.1.1"}}`)
	}))
	defer server.Close()

	broker, err := brokerFromSupervisor(context.Background(), server.Client(), server.URL, "super-secret")
	if err != nil {
		t.Fatalf("brokerFromSupervisor: %v", err)
	}

	if broker.Addr() != "core-mosquitto:1883" {
		t.Errorf("Addr() = %q", broker.Addr())
	}
	if broker.Username != "addons" || broker.Password != "broker-pass" {
		t.Errorf("credentials = %q %q", broker.Username, broker.Password)
	}
}

func TestNoBrokerIsExplainedNotHidden(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"result":"error","message":"Service does not exist"}`)
	}))
	defer server.Close()

	_, err := brokerFromSupervisor(context.Background(), server.Client(), server.URL, "token")
	if !errors.Is(err, ErrNoBroker) {
		t.Fatalf("error = %v, want ErrNoBroker", err)
	}
	if !strings.Contains(err.Error(), "Mosquitto") {
		t.Errorf("the error does not say what to do: %v", err)
	}
}

func TestAConfiguredBrokerWinsOverTheSupervisor(t *testing.T) {
	t.Setenv(envSupervisorToken, "token")

	broker, err := FindBroker(context.Background(), Broker{Host: "192.168.1.10"})
	if err != nil {
		t.Fatalf("FindBroker: %v", err)
	}
	if broker.Addr() != "192.168.1.10:1883" {
		t.Errorf("Addr() = %q, want the default port filled in", broker.Addr())
	}
}

func TestTheBrokerPasswordStaysOutOfMessages(t *testing.T) {
	broker := Broker{Host: "core-mosquitto", Port: 1883, Username: "addons", Password: "broker-pass"}

	// A Broker reaches the log and the panel, so its own rendering must not
	// carry the credentials.
	if rendered := broker.String(); strings.Contains(rendered, "broker-pass") {
		t.Errorf("String() leaks the password: %q", rendered)
	}
}

// ---------------------------------------------------------------------------
// The state document
// ---------------------------------------------------------------------------

func TestTheStatusNamesWhatIsMissing(t *testing.T) {
	bridge := testBridge(t, testConfig(), &fakeStage{}, &fakeSession{})

	// Nothing is set up at all.
	bridge.cfg.TelegramToken = ""
	if got := bridge.report(now()).Status; got != statusSetupIncomplete {
		t.Errorf("status = %q, want %q", got, statusSetupIncomplete)
	}

	bridge.cfg = testConfig()
	if got := bridge.report(now()).Status; got != statusDriveMissing {
		t.Errorf("status = %q, want %q", got, statusDriveMissing)
	}

	bridge.drive = &fakeStage{available: true}
	if got := bridge.report(now()).Status; got != statusWhatsAppMissing {
		t.Errorf("status = %q, want %q", got, statusWhatsAppMissing)
	}

	bridge.session = linkedSession()
	if got := bridge.report(now()).Status; got != statusReady {
		t.Errorf("status = %q, want %q", got, statusReady)
	}
}

// A dropped socket and an unlinked phone need different reactions from the
// user: one fixes itself, the other needs a QR code scanned. The status has to
// say which, because the socket drops and recovers many times a day.
func TestADroppedSocketIsNotAnUnlinkedPhone(t *testing.T) {
	bridge := testBridge(t, testConfig(), &fakeStage{available: true}, linkedSession())

	// Linked, but the socket is down: whatsmeow is reconnecting.
	bridge.session = &fakeSession{
		status: whatsapp.Status{State: whatsapp.StateOffline, OfflineSince: now()},
	}
	if got := bridge.report(now()).Status; got != statusWhatsAppOffline {
		t.Errorf("a linked session with no socket = %q, want %q", got, statusWhatsAppOffline)
	}

	// The phone dropped the device; this one needs a person.
	bridge.session = &fakeSession{status: whatsapp.Status{State: whatsapp.StateNeedsLink}}
	if got := bridge.report(now()).Status; got != statusWhatsAppMissing {
		t.Errorf("an unlinked session = %q, want %q", got, statusWhatsAppMissing)
	}
}

// The outage start is published so an automation can act on how long it has
// lasted without having to remember the state changes itself.
func TestTheOutageStartIsPublished(t *testing.T) {
	bridge := testBridge(t, testConfig(), &fakeStage{available: true}, linkedSession())

	if got := bridge.report(now()).WhatsAppAttributes.OfflineSince; got != "" {
		t.Errorf("a working session reports offline_since = %q, want it absent", got)
	}

	down := now().Add(-7 * time.Hour)
	bridge.session = &fakeSession{
		status: whatsapp.Status{State: whatsapp.StateOffline, OfflineSince: down},
	}

	want := down.In(bridge.cfg.Location()).Format(time.RFC3339)
	if got := bridge.report(now()).WhatsAppAttributes.OfflineSince; got != want {
		t.Errorf("offline_since = %q, want %q", got, want)
	}
}

func TestAReceiptThatWasNeverForwardedShowsAsFailed(t *testing.T) {
	bridge := testBridge(t, testConfig(), &fakeStage{available: true}, linkedSession())

	mustAdd(t, bridge.store, store.Receipt{
		Period:     "2026-08",
		FileName:   "2026-08 - Rent.jpg",
		ArchivedAt: now(),
		Status:     store.StatusArchived,
		Error:      "the recipient is not on WhatsApp",
	})

	doc := bridge.report(now())
	if doc.Status != statusDeliveryFailed {
		t.Errorf("status = %q, want %q", doc.Status, statusDeliveryFailed)
	}
	if doc.LastDelivery != nil {
		t.Errorf("last delivery = %v, want unknown until it is actually sent", *doc.LastDelivery)
	}
	if doc.LastDeliveryAttributes.Error == "" {
		t.Error("the reason it was not delivered is missing from the attributes")
	}
}

func TestADeliveredReceiptCarriesATimestamp(t *testing.T) {
	bridge := testBridge(t, testConfig(), &fakeStage{available: true}, linkedSession())

	delivered := now()
	mustAdd(t, bridge.store, store.Receipt{
		Period:      "2026-09",
		FileName:    "2026-09 - Rent.jpg",
		ArchivedAt:  now(),
		DeliveredAt: &delivered,
		Status:      store.StatusDelivered,
		DriveURL:    "https://drive.google.com/file/d/abc/view",
	})

	doc := bridge.report(now())
	if doc.Status != statusReady {
		t.Errorf("status = %q", doc.Status)
	}
	if doc.LastDelivery == nil {
		t.Fatal("last delivery is unknown after a successful send")
	}
	if _, err := time.Parse(time.RFC3339, *doc.LastDelivery); err != nil {
		t.Errorf("last delivery %q is not a timestamp Home Assistant can read: %v", *doc.LastDelivery, err)
	}
	if !doc.PeriodAttributes.Archived || !doc.PeriodAttributes.Delivered {
		t.Errorf("the current period should be marked archived and delivered: %+v", doc.PeriodAttributes)
	}
}

func TestTheReceiptListIsBounded(t *testing.T) {
	bridge := testBridge(t, testConfig(), &fakeStage{available: true}, linkedSession())

	for month := 1; month <= 12; month++ {
		for year := 2024; year <= 2026; year++ {
			mustAdd(t, bridge.store, store.Receipt{
				Period:     periodString(year, month),
				FileName:   "receipt.jpg",
				ArchivedAt: now(),
				Status:     store.StatusDelivered,
			})
		}
	}

	doc := bridge.report(now())
	if doc.Receipts != 36 {
		t.Errorf("receipts = %d, want every stored receipt counted", doc.Receipts)
	}
	if got := len(doc.ReceiptsAttributes.Receipts); got != historyLimit {
		t.Errorf("attribute list = %d entries, want it capped at %d", got, historyLimit)
	}
}

func TestAnUnknownLastDeliveryEncodesAsNull(t *testing.T) {
	bridge := testBridge(t, testConfig(), &fakeStage{}, &fakeSession{})

	payload, err := json.Marshal(bridge.report(now()))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	// Home Assistant reads a null through the value template as "None",
	// which is what leaves the sensor unknown instead of wrong.
	if !strings.Contains(string(payload), `"last_delivery":null`) {
		t.Errorf("payload does not carry a null last delivery: %s", payload)
	}
}

// ---------------------------------------------------------------------------
// Discovery payloads
// ---------------------------------------------------------------------------

func TestEveryEntityIsDiscoverable(t *testing.T) {
	messages, err := discoveryMessages(lang.For(lang.Default), "0.5.0")
	if err != nil {
		t.Fatalf("discoveryMessages: %v", err)
	}
	if len(messages) != len(entities) {
		t.Fatalf("got %d definitions for %d entities", len(messages), len(entities))
	}

	seen := map[string]bool{}
	for _, message := range messages {
		var config map[string]any
		if err := json.Unmarshal(message.Payload, &config); err != nil {
			t.Fatalf("%s: %v", message.Topic, err)
		}

		uniqueID, _ := config["unique_id"].(string)
		if uniqueID == "" || seen[uniqueID] {
			t.Errorf("%s has a missing or duplicate unique_id %q", message.Topic, uniqueID)
		}
		seen[uniqueID] = true

		if config["state_topic"] != stateTopic {
			t.Errorf("%s reads from %v", message.Topic, config["state_topic"])
		}
		if config["availability_topic"] != availabilityTopic {
			t.Errorf("%s has no availability topic", message.Topic)
		}
		device, ok := config["device"].(map[string]any)
		if !ok || device["sw_version"] != "0.5.0" {
			t.Errorf("%s is not attached to the versioned device: %v", message.Topic, config["device"])
		}
	}

	// The entity IDs are what automations refer to, so they are part of the
	// contract with the user.
	for _, want := range []string{
		"rentreport_status",
		"rentreport_current_period",
		"rentreport_last_delivery",
		"rentreport_receipts",
		"rentreport_whatsapp",
		"rentreport_google_drive",
	} {
		if !seen[want] {
			t.Errorf("entity %q is missing", want)
		}
	}
}

// ---------------------------------------------------------------------------
// Publishing
// ---------------------------------------------------------------------------

func TestTheEntitiesAreAnnouncedAndKeptUpToDate(t *testing.T) {
	broker := startRecorder(t)
	bridge := testBridge(t, testConfig(), &fakeStage{available: true}, linkedSession())
	bridge.manual = Broker{Host: "127.0.0.1", Port: broker.port()}
	bridge.interval = 20 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := bridge.Run(ctx); err != nil {
			t.Errorf("Run: %v", err)
		}
	}()

	waitUntil(t, "the entities to be announced", func() bool {
		return len(broker.matching("homeassistant/")) == len(entities) &&
			broker.last(stateTopic) != nil
	})

	for _, message := range broker.matching("homeassistant/") {
		if !message.retain {
			t.Errorf("%s was not retained, so Home Assistant would lose it on restart", message.topic)
		}
	}
	if got := broker.last(availabilityTopic); got == nil || string(got.payload) != payloadOnline {
		t.Fatalf("availability = %v, want online", got)
	}

	var first report
	if err := json.Unmarshal(broker.last(stateTopic).payload, &first); err != nil {
		t.Fatalf("state document: %v", err)
	}
	if first.Status != statusReady || first.Receipts != 0 {
		t.Errorf("first document = %+v", first)
	}

	// Nothing changed, so nothing more is sent however often the loop runs.
	before := broker.count(stateTopic)
	time.Sleep(200 * time.Millisecond)
	if after := broker.count(stateTopic); after != before {
		t.Errorf("the state was republished %d times with nothing to report", after-before)
	}

	delivered := now()
	mustAdd(t, bridge.store, store.Receipt{
		Period:      "2026-09",
		FileName:    "2026-09 - Rent.jpg",
		ArchivedAt:  now(),
		DeliveredAt: &delivered,
		Status:      store.StatusDelivered,
	})
	bridge.Nudge()

	waitUntil(t, "the new receipt to be published", func() bool {
		message := broker.last(stateTopic)
		if message == nil {
			return false
		}
		var doc report
		return json.Unmarshal(message.payload, &doc) == nil && doc.Receipts == 1
	})

	// A restarted Home Assistant re-announces itself, and the entities have to
	// come back even if the broker lost every retained message.
	definition := "homeassistant/sensor/rentreport/status/config"
	announced := broker.count(definition)
	broker.send(birthTopic, payloadOnline)

	waitUntil(t, "the entities to be published again", func() bool {
		return broker.count(definition) > announced
	})

	cancel()
	<-done

	// The bridge has stopped, but the broker still has the last packet to
	// read off the socket.
	waitUntil(t, "the entities to be marked unavailable", func() bool {
		got := broker.last(availabilityTopic)
		return got != nil && string(got.payload) == payloadOffline && got.retain
	})
}

func TestTheEntitiesCanBeSwitchedOff(t *testing.T) {
	cfg := testConfig()
	cfg.MQTTEnabled = false

	bridge := testBridge(t, cfg, &fakeStage{available: true}, linkedSession())
	bridge.manual = Broker{Host: "127.0.0.1", Port: 1}

	if err := bridge.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if status := bridge.Status(); status.Enabled {
		t.Errorf("status = %+v, want the entities reported as off", status)
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func testConfig() *config.Config {
	return &config.Config{
		TelegramToken:      "token",
		TelegramChatID:     -100,
		GoogleClientID:     "id",
		GoogleClientSecret: "secret",
		DriveFolderName:    "Rent Receipts",
		FilenameTemplate:   "{YYYY}-{MM} - Rent",
		WhatsAppRecipient:  "+5491122334455",
		WhatsAppCaption:    "Rent receipt for {MONTH} {YYYY}",
		MQTTEnabled:        true,
		RolloverDay:        28,
		Timezone:           "UTC",
		Locale:             "en",
		LogLevel:           "error",
	}
}

func testBridge(t *testing.T, cfg *config.Config, drive Stage, session Session) *Bridge {
	t.Helper()

	state, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("opening the store: %v", err)
	}

	return New(Options{
		Config:  cfg,
		Store:   state,
		Drive:   drive,
		Session: session,
		Version: "0.5.0",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:     now,
	})
}

func now() time.Time {
	return time.Date(2026, time.September, 3, 10, 30, 0, 0, time.UTC)
}

func periodString(year, month int) string {
	return time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
}

func mustAdd(t *testing.T, state *store.Store, receipt store.Receipt) {
	t.Helper()

	if err := state.AddReceipt(receipt); err != nil {
		t.Fatalf("AddReceipt: %v", err)
	}
}

type fakeStage struct {
	available bool
	reason    string
}

func (f *fakeStage) Available() bool  { return f.available }
func (f *fakeStage) Reason() lang.Ref { return lang.Msg(f.reason) }

type fakeSession struct {
	fakeStage
	status whatsapp.Status
}

func (f *fakeSession) Status() whatsapp.Status { return f.status }

// linkedSession is a session that is up. A real one that can send always
// reports StateLinked as well as being available, and the status entity now
// tells those two apart, so the fake has to be consistent about both.
func linkedSession() *fakeSession {
	return &fakeSession{
		fakeStage: fakeStage{available: true},
		status:    whatsapp.Status{State: whatsapp.StateLinked},
	}
}

// ---------------------------------------------------------------------------
// A broker that records what the bridge publishes.
// ---------------------------------------------------------------------------

type recorded struct {
	topic   string
	payload []byte
	retain  bool
}

type recorder struct {
	listener net.Listener

	mu       sync.Mutex
	messages []recorded
	conns    []net.Conn
}

func startRecorder(t *testing.T) *recorder {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listening: %v", err)
	}
	t.Cleanup(func() { listener.Close() })

	r := &recorder{listener: listener}
	go r.accept()
	return r
}

func (r *recorder) port() int {
	return r.listener.Addr().(*net.TCPAddr).Port
}

func (r *recorder) accept() {
	for {
		conn, err := r.listener.Accept()
		if err != nil {
			return
		}
		go r.serve(conn)
	}
}

func (r *recorder) serve(conn net.Conn) {
	defer conn.Close()

	reader := bufio.NewReader(conn)
	if _, _, err := readControlPacket(reader); err != nil { // CONNECT
		return
	}
	if _, err := conn.Write([]byte{0x20, 0x02, 0x00, 0x00}); err != nil { // CONNACK
		return
	}

	r.mu.Lock()
	r.conns = append(r.conns, conn)
	r.mu.Unlock()

	for {
		header, body, err := readControlPacket(reader)
		if err != nil {
			return
		}

		switch header >> 4 {
		case 3: // PUBLISH
			topic, payload, ok := splitPublish(body)
			if !ok {
				return
			}
			r.mu.Lock()
			r.messages = append(r.messages, recorded{topic: topic, payload: payload, retain: header&0x01 != 0})
			r.mu.Unlock()
		case 8: // SUBSCRIBE
			if len(body) >= 2 {
				_, _ = conn.Write([]byte{0x90, 0x03, body[0], body[1], 0x00})
			}
		case 12: // PINGREQ
			_, _ = conn.Write([]byte{0xD0, 0x00})
		case 14: // DISCONNECT
			return
		}
	}
}

// send pushes a publication to the bridge, which is how the Home Assistant
// birth message is simulated.
func (r *recorder) send(topic, payload string) {
	packet := []byte{0x30}
	body := append([]byte{byte(len(topic) >> 8), byte(len(topic))}, topic...)
	body = append(body, payload...)
	packet = append(packet, byte(len(body)))
	packet = append(packet, body...)

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, conn := range r.conns {
		_, _ = conn.Write(packet)
	}
}

func (r *recorder) last(topic string) *recorded {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i := len(r.messages) - 1; i >= 0; i-- {
		if r.messages[i].topic == topic {
			message := r.messages[i]
			return &message
		}
	}
	return nil
}

func (r *recorder) count(topic string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	count := 0
	for _, message := range r.messages {
		if message.topic == topic {
			count++
		}
	}
	return count
}

// matching returns the newest message of every topic with the given prefix.
func (r *recorder) matching(prefix string) []recorded {
	r.mu.Lock()
	defer r.mu.Unlock()

	newest := map[string]recorded{}
	for _, message := range r.messages {
		if strings.HasPrefix(message.topic, prefix) {
			newest[message.topic] = message
		}
	}

	out := make([]recorded, 0, len(newest))
	for _, message := range newest {
		out = append(out, message)
	}
	return out
}

func readControlPacket(r *bufio.Reader) (byte, []byte, error) {
	header, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}

	length, multiplier := 0, 1
	for range 4 {
		digit, err := r.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		length += int(digit&0x7f) * multiplier
		if digit&0x80 == 0 {
			break
		}
		multiplier *= 128
	}

	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, err
	}
	return header, body, nil
}

func splitPublish(body []byte) (string, []byte, bool) {
	if len(body) < 2 {
		return "", nil, false
	}
	length := int(body[0])<<8 | int(body[1])
	if len(body) < 2+length {
		return "", nil, false
	}
	return string(body[2 : 2+length]), body[2+length:], true
}

func waitUntil(t *testing.T, what string, condition func() bool) {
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
