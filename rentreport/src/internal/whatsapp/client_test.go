package whatsapp

import (
	"context"
	"path/filepath"
	"testing"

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
