// Package hass publishes the add-on state to Home Assistant as MQTT entities,
// using the discovery protocol so nothing has to be declared by hand in
// configuration.yaml.
package hass

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// supervisorURL is the internal API every add-on can reach.
	supervisorURL = "http://supervisor"
	// envSupervisorToken is injected by the Supervisor into the add-on.
	envSupervisorToken = "SUPERVISOR_TOKEN"

	defaultPort    = 1883
	defaultSSLPort = 8883

	supervisorTimeout = 15 * time.Second
)

// ErrNoBroker means no MQTT broker could be found, which simply turns the
// Home Assistant entities off. Everything else keeps working.
var ErrNoBroker = errors.New("no MQTT broker is available")

// Broker is how to reach the MQTT broker.
type Broker struct {
	Host     string
	Port     int
	SSL      bool
	Username string
	Password string
}

// Addr renders the broker as host:port.
func (b Broker) Addr() string {
	return net.JoinHostPort(b.Host, strconv.Itoa(b.Port))
}

// Configured reports whether the broker can be dialled.
func (b Broker) Configured() bool {
	return b.Host != "" && b.Port > 0
}

// String deliberately omits the credentials: a Broker ends up in log lines and
// on the panel, and the broker password is not ours to spread around.
func (b Broker) String() string {
	if !b.Configured() {
		return "none"
	}
	return b.Addr()
}

// withDefaults fills in the port and normalizes the host.
func (b Broker) withDefaults() Broker {
	b.Host = strings.TrimSpace(b.Host)
	if b.Port <= 0 {
		b.Port = defaultPort
		if b.SSL {
			b.Port = defaultSSLPort
		}
	}
	return b
}

// FindBroker resolves the broker to publish to: the one configured by hand if
// there is one, otherwise the one Home Assistant hands out to add-ons.
func FindBroker(ctx context.Context, manual Broker) (Broker, error) {
	if manual.Host != "" {
		return manual.withDefaults(), nil
	}

	token := os.Getenv(envSupervisorToken)
	if token == "" {
		return Broker{}, fmt.Errorf("%w: not running under the Home Assistant Supervisor, so set mqtt_host to publish entities", ErrNoBroker)
	}
	return brokerFromSupervisor(ctx, http.DefaultClient, supervisorURL, token)
}

// brokerFromSupervisor asks the Supervisor for the MQTT service the add-on
// declared as wanted in config.yaml.
func brokerFromSupervisor(ctx context.Context, client *http.Client, baseURL, token string) (Broker, error) {
	ctx, cancel := context.WithTimeout(ctx, supervisorTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/services/mqtt", nil)
	if err != nil {
		return Broker{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(req)
	if err != nil {
		return Broker{}, fmt.Errorf("asking the Supervisor for the MQTT service: %w", err)
	}
	defer resp.Body.Close()

	var payload struct {
		Result  string `json:"result"`
		Message string `json:"message"`
		Data    struct {
			Host     string `json:"host"`
			Port     int    `json:"port"`
			SSL      bool   `json:"ssl"`
			Username string `json:"username"`
			Password string `json:"password"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return Broker{}, fmt.Errorf("reading the Supervisor answer: %w", err)
	}

	if resp.StatusCode != http.StatusOK || payload.Result != "ok" || payload.Data.Host == "" {
		return Broker{}, fmt.Errorf("%w: Home Assistant has no MQTT broker set up. Install the Mosquitto broker add-on, or point mqtt_host at your own", ErrNoBroker)
	}

	return Broker{
		Host:     payload.Data.Host,
		Port:     payload.Data.Port,
		SSL:      payload.Data.SSL,
		Username: payload.Data.Username,
		Password: payload.Data.Password,
	}.withDefaults(), nil
}
