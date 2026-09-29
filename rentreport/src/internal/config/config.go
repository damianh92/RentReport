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

	"rentreport/internal/lang"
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
	// WhatsAppAlertHours is how long the session may stay unusable before
	// Telegram is told. Zero switches the warning off.
	WhatsAppAlertHours int    `json:"whatsapp_alert_hours"`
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
	// localeFallback records that the configured language was not one the
	// add-on speaks, so start-up can say so instead of silently using English.
	localeFallback string
}

// Defaults kept in sync with the options block of config.yaml.
const (
	defaultDriveFolderName  = "Rent Receipts"
	defaultFilenameTemplate = "{YYYY}-{MM} - Rent"
	defaultWhatsAppCaption  = "Rent receipt for {MONTH} {YYYY}"
	defaultWhatsAppAlert    = 6
	maxWhatsAppAlertHours   = 720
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
	// Presetting these is what makes an absent key take the default while an
	// explicit zero or false still turns the feature off.
	cfg := &Config{MQTTEnabled: true, WhatsAppAlertHours: defaultWhatsAppAlert}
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
	if c.WhatsAppAlertHours < 0 || c.WhatsAppAlertHours > maxWhatsAppAlertHours {
		c.WhatsAppAlertHours = defaultWhatsAppAlert
	}
	if c.RolloverDay < 1 || c.RolloverDay > 31 {
		c.RolloverDay = defaultRolloverDay
	}
	if strings.TrimSpace(c.Timezone) == "" {
		c.Timezone = defaultTimezone
	}
	c.Locale = strings.ToLower(strings.TrimSpace(c.Locale))
	if !lang.Supported(c.Locale) {
		if c.Locale != "" {
			c.localeFallback = c.Locale
		}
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

// WhatsAppAlertAfter is how long the session may stay unusable before Telegram
// is told. Zero means never: the socket drops and recovers many times a day,
// and only a long outage is worth waking the user for.
func (c *Config) WhatsAppAlertAfter() time.Duration {
	return time.Duration(c.WhatsAppAlertHours) * time.Hour
}

// Lang returns the catalog of the configured language. Every user facing
// string in the add-on is rendered through it.
func (c *Config) Lang() *lang.Catalog {
	return lang.For(c.Locale)
}

// UnknownLocale returns the language that was asked for and could not be
// served, empty when the configured one was fine.
func (c *Config) UnknownLocale() string {
	return c.localeFallback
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

// Check is a single setup requirement rendered on the status page. Both texts
// are deferred: config is loaded before the locale is known to anything, and
// the same check is shown on the panel, on Telegram and in Home Assistant.
type Check struct {
	Name   lang.Ref
	OK     bool
	Detail lang.Ref
}

// Checks reports what is still missing before the add-on can do its job.
// Each entry maps to one step of the setup documented in DOCS.md.
func (c *Config) Checks() []Check {
	checks := []Check{
		{
			Name:   lang.Msg("check.token.name"),
			OK:     c.TelegramToken != "",
			Detail: telegramTokenDetail(c.TelegramToken),
		},
		{
			Name:   lang.Msg("check.chat.name"),
			OK:     c.TelegramChatID != 0,
			Detail: telegramChatDetail(c.TelegramChatID),
		},
		{
			Name:   lang.Msg("check.google.name"),
			OK:     c.GoogleClientID != "" && c.GoogleClientSecret != "",
			Detail: googleClientDetail(c.GoogleClientID, c.GoogleClientSecret),
		},
		{
			Name:   lang.Msg("check.recipient.name"),
			OK:     phonePattern.MatchString(c.WhatsAppRecipient),
			Detail: recipientDetail(c.WhatsAppRecipient),
		},
		{
			Name:   lang.Msg("check.timezone.name"),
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

func telegramTokenDetail(token string) lang.Ref {
	if token == "" {
		return lang.Msg("check.token.unset")
	}
	return lang.Msg("check.token.set")
}

func telegramChatDetail(chatID int64) lang.Ref {
	if chatID == 0 {
		return lang.Msg("check.chat.unset")
	}
	return lang.Msg("check.chat.set", chatID)
}

func googleClientDetail(clientID, clientSecret string) lang.Ref {
	switch {
	case clientID == "" && clientSecret == "":
		return lang.Msg("check.google.unset")
	case clientID == "":
		return lang.Msg("check.google.no_id")
	case clientSecret == "":
		return lang.Msg("check.google.no_secret")
	default:
		return lang.Msg("check.google.set")
	}
}

func recipientDetail(recipient string) lang.Ref {
	if recipient == "" {
		return lang.Msg("check.recipient.unset")
	}
	if !phonePattern.MatchString(recipient) {
		return lang.Msg("check.recipient.invalid", recipient)
	}
	return lang.Msg("check.recipient.set", recipient)
}

func timezoneDetail(name string, err error) lang.Ref {
	if err != nil {
		return lang.Msg("check.timezone.failed", name)
	}
	return lang.Msg("check.timezone.ok", name)
}
