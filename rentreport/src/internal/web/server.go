// Package web serves the setup and status panel exposed through Home
// Assistant Ingress.
package web

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	"rentreport/internal/config"
	"rentreport/internal/period"
)

//go:embed templates/*.html
var templateFS embed.FS

var templates = template.Must(template.ParseFS(templateFS, "templates/*.html"))

// Server renders the Ingress panel.
type Server struct {
	cfg       *config.Config
	version   string
	startedAt time.Time
	log       *slog.Logger
}

// New builds the Ingress HTTP handler.
func New(cfg *config.Config, version string, log *slog.Logger) *Server {
	return &Server{
		cfg:       cfg,
		version:   version,
		startedAt: time.Now(),
		log:       log,
	}
}

// Handler returns the router for the panel.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /", s.handleStatus)
	return mux
}

type statusView struct {
	Version         string
	Uptime          string
	Ready           bool
	Checks          []config.Check
	LocalTime       string
	Timezone        string
	Period          string
	PeriodLabel     string
	RolloverDay     int
	DrivePath       string
	FilenamePreview string
	CaptionPreview  string
	Recipient       string
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	// The mux pattern "GET /" matches every unmatched path; only the root
	// serves the panel.
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	now := time.Now().In(s.cfg.Location())
	current := period.For(now, s.cfg.RolloverDay)

	view := statusView{
		Version:         s.version,
		Uptime:          formatUptime(time.Since(s.startedAt)),
		Ready:           s.cfg.Ready(),
		Checks:          s.cfg.Checks(),
		LocalTime:       now.Format("2006-01-02 15:04"),
		Timezone:        s.cfg.Timezone,
		Period:          current.String(),
		PeriodLabel:     current.Format("{MONTH} {YYYY}", s.cfg.Locale),
		RolloverDay:     s.cfg.RolloverDay,
		DrivePath:       fmt.Sprintf("%s/%d", s.cfg.DriveFolderName, current.Year),
		FilenamePreview: current.Format(s.cfg.FilenameTemplate, s.cfg.Locale),
		CaptionPreview:  current.Format(s.cfg.WhatsAppCaption, s.cfg.Locale),
		Recipient:       s.cfg.WhatsAppRecipient,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := templates.ExecuteTemplate(w, "status.html", view); err != nil {
		s.log.Error("rendering status page failed", "error", err)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"version":        s.version,
		"uptime_seconds": int(time.Since(s.startedAt).Seconds()),
		"configured":     s.cfg.Ready(),
	})
}

func formatUptime(d time.Duration) string {
	d = d.Round(time.Second)

	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	minutes := int(d.Minutes()) % 60
	seconds := int(d.Seconds()) % 60

	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}
