package config

import (
	"os"
	"path/filepath"
	"testing"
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
