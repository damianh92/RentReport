package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rentreport/internal/lang"
)

// TestTheEntitiesAreOnUnlessTurnedOff pins the one option whose default is not
// its zero value: an options file written before the entities existed, or one
// hand-written for development, still publishes them.
func TestTheEntitiesAreOnUnlessTurnedOff(t *testing.T) {
	tests := []struct {
		name    string
		options string
		want    bool
	}{
		{name: "absent", options: `{"telegram_token":"t"}`, want: true},
		{name: "enabled", options: `{"mqtt_enabled":true}`, want: true},
		{name: "disabled", options: `{"mqtt_enabled":false}`, want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := load(t, test.options)

			if cfg.MQTTEnabled != test.want {
				t.Errorf("MQTTEnabled = %v, want %v", cfg.MQTTEnabled, test.want)
			}
		})
	}
}

// The outage warning is the other option whose default is not its zero value:
// zero is a meaningful setting that switches it off, so an absent key has to
// arrive as the default instead.
func TestTheOutageWarningDefaultsToSixHours(t *testing.T) {
	tests := []struct {
		name    string
		options string
		want    time.Duration
	}{
		{name: "absent", options: `{"telegram_token":"t"}`, want: 6 * time.Hour},
		{name: "set", options: `{"whatsapp_alert_hours":48}`, want: 48 * time.Hour},
		{name: "off", options: `{"whatsapp_alert_hours":0}`, want: 0},
		// Out of range is a typo, not an instruction: fall back rather than
		// leave the session unwatched for a decade.
		{name: "negative", options: `{"whatsapp_alert_hours":-3}`, want: 6 * time.Hour},
		{name: "absurd", options: `{"whatsapp_alert_hours":100000}`, want: 6 * time.Hour},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := load(t, test.options).WhatsAppAlertAfter(); got != test.want {
				t.Errorf("WhatsAppAlertAfter = %v, want %v", got, test.want)
			}
		})
	}
}

func TestABrokerOutOfRangeIsIgnored(t *testing.T) {
	cfg := load(t, `{"mqtt_host":"  broker.lan  ","mqtt_port":70000}`)

	if cfg.MQTTHost != "broker.lan" {
		t.Errorf("MQTTHost = %q, want it trimmed", cfg.MQTTHost)
	}
	// Zero means "use the default port" rather than a port that cannot exist.
	if cfg.MQTTPort != 0 {
		t.Errorf("MQTTPort = %d, want 0", cfg.MQTTPort)
	}
}

func load(t *testing.T, options string) *Config {
	t.Helper()

	path := filepath.Join(t.TempDir(), "options.json")
	if err := os.WriteFile(path, []byte(options), 0o600); err != nil {
		t.Fatalf("writing options: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

// TestAnUnknownLanguageFallsBackAndSaysSo keeps a typo in the locale option
// from leaving the panel blank: it falls back to English and records what was
// asked for, so start-up can warn about it.
func TestAnUnknownLanguageFallsBackAndSaysSo(t *testing.T) {
	cases := []struct {
		option   string
		want     string
		reported string
	}{
		{option: `"es"`, want: "es"},
		{option: `"EN"`, want: "en"},
		{option: `" es "`, want: "es"},
		{option: `""`, want: "en"},
		{option: `"fr"`, want: "en", reported: "fr"},
		{option: `"klingon"`, want: "en", reported: "klingon"},
	}

	for _, tc := range cases {
		t.Run(tc.option, func(t *testing.T) {
			cfg := load(t, `{"locale": `+tc.option+`}`)

			if cfg.Locale != tc.want {
				t.Errorf("locale = %q, want %q", cfg.Locale, tc.want)
			}
			if cfg.UnknownLocale() != tc.reported {
				t.Errorf("UnknownLocale() = %q, want %q", cfg.UnknownLocale(), tc.reported)
			}
			if cfg.Lang().Locale() != tc.want {
				t.Errorf("the catalog is %q, want %q", cfg.Lang().Locale(), tc.want)
			}
		})
	}
}

// TestTheChecksNameThemselvesInBothLanguages walks the setup checklist through
// every catalog, since it is the first thing a new user reads.
func TestTheChecksNameThemselvesInBothLanguages(t *testing.T) {
	cfg := load(t, `{"telegram_chat_id": -100123, "timezone": "Mars/Olympus"}`)

	for _, locale := range lang.Locales() {
		catalog := lang.For(locale)

		for _, check := range cfg.Checks() {
			name, detail := catalog.Render(check.Name), catalog.Render(check.Detail)
			if name == "" || strings.HasPrefix(name, "!") {
				t.Errorf("%s: a check has no name: %q", locale, name)
			}
			if detail == "" || strings.HasPrefix(detail, "!") {
				t.Errorf("%s: %q has no detail: %q", locale, name, detail)
			}
		}
	}
}
