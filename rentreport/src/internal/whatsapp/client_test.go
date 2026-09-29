package whatsapp

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"rentreport/internal/lang"
)

func TestNormalizeNumber(t *testing.T) {
	accepted := map[string]string{
		"+54 9 11 2233-4455": "5491122334455",
		"+5491122334455":     "5491122334455",
		"5491122334455":      "5491122334455",
		"(011) 15-2233-4455": "0111522334455",
	}
	for input, want := range accepted {
		got, err := normalizeNumber(input)
		if err != nil {
			t.Errorf("normalizeNumber(%q): %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("normalizeNumber(%q) = %q, want %q", input, got, want)
		}
	}

	for _, input := range []string{"", "12345", "not a number", "+123456789012345678"} {
		if got, err := normalizeNumber(input); err == nil {
			t.Errorf("normalizeNumber(%q) = %q, want an error", input, got)
		}
	}
}

func TestASessionThatHasNotStartedSaysSo(t *testing.T) {
	client := New(Options{Path: filepath.Join(t.TempDir(), "whatsapp.db")})

	if client.Available() {
		t.Error("a session that never ran reports itself available")
	}
	if got := client.Reason(); got.Key != "stage.whatsapp.starting" {
		t.Errorf("reason = %q, want it to say the session is still starting", got.Key)
	}
	if err := client.Link(); err == nil {
		t.Error("Link succeeded before the session was opened")
	}
	if err := client.Unlink(context.Background()); err == nil {
		t.Error("Unlink succeeded before the session was opened")
	}
	if status := client.Status(); status.Linked() {
		t.Errorf("state = %q, want an unlinked session", status.State)
	}
}

func TestStatusChangesReachTheListener(t *testing.T) {
	var seen []Status
	client := New(Options{
		Path:     filepath.Join(t.TempDir(), "whatsapp.db"),
		OnStatus: func(status Status) { seen = append(seen, status) },
	})

	client.publish(func(s *Status) {
		s.State = StateNeedsLink
		s.Detail = lang.Msg("wa.scan_qr")
	})
	// The same state again is not a change and must not be republished, or
	// the user would be notified over and over.
	client.publish(func(s *Status) {
		s.State = StateNeedsLink
		s.Detail = lang.Msg("wa.scan_qr")
	})
	client.publish(func(s *Status) {
		s.State = StateLinked
		s.Detail = lang.Msg("wa.connected")
	})

	if len(seen) != 2 {
		t.Fatalf("%d notifications, want one per actual change", len(seen))
	}
	if seen[0].State != StateNeedsLink || seen[1].State != StateLinked {
		t.Errorf("states = %q then %q, want needs link then linked", seen[0].State, seen[1].State)
	}
	if !seen[1].Linked() {
		t.Error("a linked session does not report itself linked")
	}
}

// The length of the current outage is what tells a routine reconnect apart
// from one worth warning the user about, so the clock has to start when the
// session stops being usable and reset when it comes back.
func TestTheOutageIsTimedFromWhenItStarted(t *testing.T) {
	clock := time.Date(2026, 9, 26, 1, 14, 0, 0, time.UTC)
	client := New(Options{
		Path: filepath.Join(t.TempDir(), "whatsapp.db"),
		Now:  func() time.Time { return clock },
	})

	client.publish(func(s *Status) { s.State = StateOffline })
	started := client.Status().OfflineSince
	if !started.Equal(clock) {
		t.Fatalf("offline since %v, want %v", started, clock)
	}

	// Still down five hours later: the start must not have moved, or every
	// status update would postpone the warning for ever.
	clock = clock.Add(5 * time.Hour)
	client.publish(func(s *Status) { s.Detail = lang.Msg("wa.reconnecting") })
	if got := client.Status().OfflineSince; !got.Equal(started) {
		t.Errorf("offline since %v after five hours down, want it unchanged at %v", got, started)
	}

	client.publish(func(s *Status) { s.State = StateLinked })
	if got := client.Status().OfflineSince; !got.IsZero() {
		t.Errorf("a reconnected session is still offline since %v", got)
	}

	// A session waiting for a QR code cannot send either, so it counts.
	clock = clock.Add(time.Hour)
	client.publish(func(s *Status) { s.State = StateNeedsLink })
	if got := client.Status().OfflineSince; !got.Equal(clock) {
		t.Errorf("an unlinked session is offline since %v, want %v", got, clock)
	}
}

// The watchdog must leave whatsmeow's own reconnect alone. It recovers within
// seconds dozens of times a day, and a second Connect racing it would be worse
// than the wait.
func TestTheWatchdogWaitsBeforeInterfering(t *testing.T) {
	clock := time.Date(2026, 9, 26, 1, 14, 0, 0, time.UTC)
	client := New(Options{
		Path: filepath.Join(t.TempDir(), "whatsapp.db"),
		Now:  func() time.Time { return clock },
	})

	// No whatsmeow client at all: the watchdog has nothing to act on and must
	// not panic reaching for it.
	client.reconnectIfStuck()

	client.publish(func(s *Status) { s.State = StateOffline })
	began := clock
	for _, elapsed := range []time.Duration{0, time.Minute, reconnectAfter - time.Second} {
		clock = began.Add(elapsed)
		if client.stuck() {
			t.Errorf("after %v down the watchdog already wants to step in", elapsed)
		}
	}

	clock = began.Add(reconnectAfter)
	if !client.stuck() {
		t.Errorf("after %v down the watchdog is still waiting", reconnectAfter)
	}

	client.publish(func(s *Status) { s.State = StateLinked })
	if client.stuck() {
		t.Error("the watchdog wants to reconnect a session that is connected")
	}
}
