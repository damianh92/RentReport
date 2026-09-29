package main

import (
	"log/slog"
	"testing"
	"time"

	"rentreport/internal/lang"
	"rentreport/internal/whatsapp"
)

func testNotifier(t *testing.T) (*notifier, *[]string) {
	t.Helper()

	var sent []string
	notify := &notifier{log: slog.New(slog.DiscardHandler), t: lang.For("en")}
	notify.setSender(func(text string) { sent = append(sent, text) })

	return notify, &sent
}

// The socket drops and recovers dozens of times a day, so a warning is only
// worth sending once an outage has outlasted the configured window, and only
// once per outage.
func TestALongOutageIsReportedOnce(t *testing.T) {
	notify, sent := testNotifier(t)
	const window = 6 * time.Hour

	// Up: nothing to say.
	notify.checkSession(whatsapp.Status{State: whatsapp.StateLinked}, window)

	// Down, but well inside the window.
	notify.checkSession(whatsapp.Status{
		State:        whatsapp.StateOffline,
		OfflineSince: time.Now().Add(-90 * time.Minute),
	}, window)

	if len(*sent) != 0 {
		t.Fatalf("sent %q before the window had passed", *sent)
	}

	down := whatsapp.Status{
		State:        whatsapp.StateOffline,
		OfflineSince: time.Now().Add(-7 * time.Hour),
	}
	notify.checkSession(down, window)
	if len(*sent) != 1 {
		t.Fatalf("%d messages after seven hours down, want exactly one", len(*sent))
	}

	// Still down on the next few checks: the user was already told.
	notify.checkSession(down, window)
	notify.checkSession(down, window)
	if len(*sent) != 1 {
		t.Fatalf("messages = %q, want the warning not to repeat", *sent)
	}

	notify.checkSession(whatsapp.Status{State: whatsapp.StateLinked}, window)
	if len(*sent) != 2 {
		t.Fatalf("%d messages, want one more saying the session is back", len(*sent))
	}
	if (*sent)[1] != lang.For("en").T("notify.back_online") {
		t.Errorf("recovery message = %q", (*sent)[1])
	}

	// A second outage is a new episode and is reported again.
	notify.checkSession(down, window)
	if len(*sent) != 3 {
		t.Errorf("%d messages, want the next outage reported too", len(*sent))
	}
}

// A zero window switches the warning off, which is what the option documents.
func TestTheOutageWarningCanBeSwitchedOff(t *testing.T) {
	notify, sent := testNotifier(t)

	notify.checkSession(whatsapp.Status{
		State:        whatsapp.StateOffline,
		OfflineSince: time.Now().Add(-30 * 24 * time.Hour),
	}, 0)

	if len(*sent) != 0 {
		t.Errorf("sent %q with the warning switched off", *sent)
	}
}

// Coming back from being unlinked already says so, so the outage warning must
// not add a second message about the same recovery.
func TestARelinkedSessionIsAnnouncedOnce(t *testing.T) {
	notify, sent := testNotifier(t)
	const window = 6 * time.Hour

	notify.checkSession(whatsapp.Status{
		State:        whatsapp.StateNeedsLink,
		OfflineSince: time.Now().Add(-9 * time.Hour),
	}, window)
	if len(*sent) != 1 {
		t.Fatalf("%d messages, want the outage reported", len(*sent))
	}

	// The phone is linked again: onStatus sends its own message.
	notify.last = whatsapp.StateNeedsLink
	notify.onStatus(whatsapp.Status{State: whatsapp.StateLinked})
	if len(*sent) != 2 || (*sent)[1] != lang.For("en").T("notify.relinked") {
		t.Fatalf("messages = %q, want the relinked message", *sent)
	}

	// And the outage watcher stays quiet about it.
	notify.checkSession(whatsapp.Status{State: whatsapp.StateLinked}, window)
	if len(*sent) != 2 {
		t.Errorf("messages = %q, want no second announcement", *sent)
	}
}

func TestHumanDuration(t *testing.T) {
	cases := map[time.Duration]string{
		6 * time.Hour:       "6 h",
		time.Hour:           "1 h",
		47 * time.Hour:      "47 h",
		48 * time.Hour:      "2 d",
		30 * 24 * time.Hour: "30 d",
	}
	for input, want := range cases {
		if got := humanDuration(input); got != want {
			t.Errorf("humanDuration(%v) = %q, want %q", input, got, want)
		}
	}
}
