// Package config loads and validates the add-on options that the Home
// Assistant Supervisor writes to /data/options.json.
package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"
)

// DefaultPath is where the Supervisor renders the add-on options.
const DefaultPath = "/data/options.json"

// DataDir is the add-on persistent volume. Tokens, the WhatsApp session and
// the receipt history live here and survive restarts and updates.
const DataDir = "/data"

// Config mirrors the options schema declared in config.yaml.
type Config struct {
	TelegramToken      string `json:"telegram_token"`
	TelegramChatID     int64  `json:"telegram_chat_id"`
	GoogleClientID     string `json:"google_client_id"`
	GoogleClientSecret string `json:"google_client_secret"`
	DriveFolderName    string `json:"drive_folder_name"`
	FilenameTemplate   string `json:"filename_template"`
	WhatsAppRecipient  string `json:"whatsapp_recipient"`
	WhatsAppCaption    string `json:"whatsapp_caption"`
	MQTTEnabled        bool   `json:"mqtt_enabled"`
	MQTTHost           string `json:"mqtt_host"`
	MQTTPort           int    `json:"mqtt_port"`
	MQTTUsername       string `json:"mqtt_username"`
	MQTTPassword       string `json:"mqtt_password"`
	RolloverDay        int    `json:"rollover_day"`
	Timezone           string `json:"timezone"`
	Locale             string `json:"locale"`
	LogLevel           string `json:"log_level"`

	// location is resolved once from Timezone; it falls back to UTC when the
	// configured zone cannot be loaded.
	location *time.Location
	tzErr    error
}

// Defaults kept in sync with the options block of config.yaml.
const (
	defaultDriveFolderName  = "Rent Receipts"
	defaultFilenameTemplate = "{YYYY}-{MM} - Rent"
	defaultWhatsAppCaption  = "Rent receipt for {MONTH} {YYYY}"
	defaultRolloverDay      = 28
	defaultTimezone         = "UTC"
	defaultLocale           = "en"
	defaultLogLevel         = "info"
)

var phonePattern = regexp.MustCompile(`^\+?[0-9]{8,15}$`)

// Load reads the options file and applies defaults. A missing or malformed
// file is an error; missing individual settings are not, so the add-on can
// still boot and guide the user through setup from the Ingress panel.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading options file: %w", err)
	}

	// Unmarshal leaves absent keys alone, so presetting the value here is
	// what makes the entities opt out rather than opt in.
	cfg := &Config{MQTTEnabled: true}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parsing options file: %w", err)
	}

	cfg.applyDefaults()
	cfg.resolveLocation()

	return cfg, nil
}

func (c *Config) applyDefaults() {
	c.TelegramToken = strings.TrimSpace(c.TelegramToken)
	c.GoogleClientID = strings.TrimSpace(c.GoogleClientID)
	c.GoogleClientSecret = strings.TrimSpace(c.GoogleClientSecret)
	c.WhatsAppRecipient = strings.ReplaceAll(strings.TrimSpace(c.WhatsAppRecipient), " ", "")
	c.MQTTHost = strings.TrimSpace(c.MQTTHost)
	c.MQTTUsername = strings.TrimSpace(c.MQTTUsername)

	c.DriveFolderName = normalizeFolderPath(c.DriveFolderName)
	if c.DriveFolderName == "" {
		c.DriveFolderName = defaultDriveFolderName
	}
	if strings.TrimSpace(c.FilenameTemplate) == "" {
		c.FilenameTemplate = defaultFilenameTemplate
	}
	if strings.TrimSpace(c.WhatsAppCaption) == "" {
		c.WhatsAppCaption = defaultWhatsAppCaption
	}
	if c.MQTTPort < 0 || c.MQTTPort > 65535 {
		c.MQTTPort = 0
	}
	if c.RolloverDay < 1 || c.RolloverDay > 31 {
		c.RolloverDay = defaultRolloverDay
	}
	if strings.TrimSpace(c.Timezone) == "" {
		c.Timezone = defaultTimezone
	}
	if strings.TrimSpace(c.Locale) == "" {
		c.Locale = defaultLocale
	}
	if strings.TrimSpace(c.LogLevel) == "" {
		c.LogLevel = defaultLogLevel
	}
}

// normalizeFolderPath cleans up the Drive folder path. It may name a single
// folder or a nested one such as "Documents/Rent/Receipts"; empty segments and
// path tricks are dropped, since each segment becomes one Drive folder.
func normalizeFolderPath(value string) string {
	segments := make([]string, 0, 4)
	for _, segment := range strings.Split(value, "/") {
		segment = strings.TrimSpace(segment)
		if segment == "" || segment == "." || segment == ".." {
			continue
		}
		segments = append(segments, segment)
	}
	return strings.Join(segments, "/")
}

// DriveFolderSegments returns the folder path split into the levels that have
// to exist in Drive.
func (c *Config) DriveFolderSegments() []string {
	if c.DriveFolderName == "" {
		return nil
	}
	return strings.Split(c.DriveFolderName, "/")
}

func (c *Config) resolveLocation() {
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		c.location, c.tzErr = time.UTC, err
		return
	}
	c.location, c.tzErr = loc, nil
}

// Location returns the configured time zone, or UTC when it could not be
// loaded. The period of a receipt depends on the local date, so this matters.
func (c *Config) Location() *time.Location {
	if c.location == nil {
		return time.UTC
	}
	return c.location
}

// SlogLevel maps the log_level option onto a slog level.
func (c *Config) SlogLevel() slog.Level {
	switch strings.ToLower(c.LogLevel) {
	case "trace", "debug":
		return slog.LevelDebug
	case "warning", "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// Check is a single setup requirement rendered on the status page.
type Check struct {
	Name   string
	OK     bool
	Detail string
}

// Checks reports what is still missing before the add-on can do its job.
// Each entry maps to one step of the setup documented in DOCS.md.
func (c *Config) Checks() []Check {
	checks := []Check{
		{
			Name:   "Telegram bot token",
			OK:     c.TelegramToken != "",
			Detail: telegramTokenDetail(c.TelegramToken),
		},
		{
			Name:   "Telegram chat",
			OK:     c.TelegramChatID != 0,
			Detail: telegramChatDetail(c.TelegramChatID),
		},
		{
			Name:   "Google OAuth client",
			OK:     c.GoogleClientID != "" && c.GoogleClientSecret != "",
			Detail: googleClientDetail(c.GoogleClientID, c.GoogleClientSecret),
		},
		{
			Name:   "WhatsApp recipient",
			OK:     phonePattern.MatchString(c.WhatsAppRecipient),
			Detail: recipientDetail(c.WhatsAppRecipient),
		},
		{
			Name:   "Time zone",
			OK:     c.tzErr == nil,
			Detail: timezoneDetail(c.Timezone, c.tzErr),
		},
	}
	return checks
}

// Ready reports whether every configuration check passes.
func (c *Config) Ready() bool {
	for _, check := range c.Checks() {
		if !check.OK {
			return false
		}
	}
	return true
}

func telegramTokenDetail(token string) string {
	if token == "" {
		return "Not set. Create a bot with @BotFather and paste its token."
	}
	return "Set."
}

func telegramChatDetail(chatID int64) string {
	if chatID == 0 {
		return "Not set. Add the bot to your private group; the log will report the chat ID of any message it receives."
	}
	return fmt.Sprintf("Listening to chat %d.", chatID)
}

func googleClientDetail(clientID, clientSecret string) string {
	switch {
	case clientID == "" && clientSecret == "":
		return "Not set. Create a Desktop app OAuth client with the drive.file scope."
	case clientID == "":
		return "Client ID is missing."
	case clientSecret == "":
		return "Client secret is missing."
	default:
		return "Set. Authorization is completed from this panel."
	}
}

func recipientDetail(recipient string) string {
	if recipient == "" {
		return "Not set. Use the international format, for example +5491122334455."
	}
	if !phonePattern.MatchString(recipient) {
		return fmt.Sprintf("%q is not a valid international phone number.", recipient)
	}
	return fmt.Sprintf("Receipts will be sent to %s.", recipient)
}

func timezoneDetail(name string, err error) string {
	if err != nil {
		return fmt.Sprintf("%q could not be loaded, falling back to UTC.", name)
	}
	return name
}
