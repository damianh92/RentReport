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
	"rentreport/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

var templates = template.Must(template.ParseFS(templateFS, "templates/*.html"))

// Server renders the Ingress panel.
type Server struct {
	cfg       *config.Config
	store     *store.Store
	runtime   *Runtime
	version   string
	startedAt time.Time
	log       *slog.Logger
}

// New builds the Ingress HTTP handler.
func New(cfg *config.Config, st *store.Store, rt *Runtime, version string, log *slog.Logger) *Server {
	return &Server{
		cfg:       cfg,
		store:     st,
		runtime:   rt,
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
	Telegram        WorkerState
	PendingCount    int
	Receipts        []receiptView
}

// receiptView is one row of the archived receipts table.
type receiptView struct {
	Period     string
	Label      string
	FileName   string
	Size       string
	ArchivedAt string
	Delivered  string
	DriveURL   string
	Status     string
	Error      string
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
		Telegram:        s.runtime.Telegram(),
		PendingCount:    s.store.PendingCount(),
		Receipts:        s.receiptViews(),
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := templates.ExecuteTemplate(w, "status.html", view); err != nil {
		s.log.Error("rendering status page failed", "error", err)
	}
}

// receiptViews renders the archived receipts for the panel table.
func (s *Server) receiptViews() []receiptView {
	loc := s.cfg.Location()
	stored := s.store.Receipts()

	views := make([]receiptView, 0, len(stored))
	for _, r := range stored {
		view := receiptView{
			Period:     r.Period,
			Label:      r.Period,
			FileName:   r.FileName,
			Size:       humanSize(r.Size),
			ArchivedAt: r.ArchivedAt.In(loc).Format("2006-01-02 15:04"),
			Delivered:  "\u2014",
			DriveURL:   r.DriveURL,
			Status:     string(r.Status),
			Error:      r.Error,
		}
		if parsed, err := period.Parse(r.Period); err == nil {
			view.Label = parsed.Format("{MONTH} {YYYY}", s.cfg.Locale)
		}
		if r.DeliveredAt != nil {
			view.Delivered = r.DeliveredAt.In(loc).Format("2006-01-02 15:04")
		}
		views = append(views, view)
	}
	return views
}

// humanSize renders a byte count for humans.
func humanSize(n int64) string {
	switch {
	case n <= 0:
		return "\u2014"
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	telegram := s.runtime.Telegram()
	_ = json.NewEncoder(w).Encode(map[string]any{
		"version":        s.version,
		"uptime_seconds": int(time.Since(s.startedAt).Seconds()),
		"configured":     s.cfg.Ready(),
		"telegram":       telegram.Detail,
		"telegram_error": telegram.Err,
		"pending":        s.store.PendingCount(),
		"receipts":       len(s.store.Receipts()),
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
