// Package web serves the setup and status panel exposed through Home
// Assistant Ingress.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"rentreport/internal/config"
	"rentreport/internal/period"
	"rentreport/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

var templates = template.Must(template.ParseFS(templateFS, "templates/*.html"))

// maxFormBytes bounds a panel form submission. The only field is an
// authorization code.
const maxFormBytes = 64 << 10

// GoogleAuth is the Google Drive authorization flow, driven from the panel.
type GoogleAuth interface {
	Configured() bool
	Authorized() bool
	LinkedAt() time.Time
	Error() string
	AuthCodeURL() (string, error)
	Exchange(ctx context.Context, pasted string) error
	Forget() error
}

// DriveChecker verifies that the Drive folder tree can be reached.
type DriveChecker interface {
	CheckYear(ctx context.Context, year int) (string, error)
	ResetCache()
}

// Server renders the Ingress panel.
type Server struct {
	cfg       *config.Config
	store     *store.Store
	runtime   *Runtime
	google    GoogleAuth
	drive     DriveChecker
	version   string
	startedAt time.Time
	log       *slog.Logger
}

// Options configures the panel.
type Options struct {
	Config  *config.Config
	Store   *store.Store
	Runtime *Runtime
	Google  GoogleAuth
	Drive   DriveChecker
	Version string
	Logger  *slog.Logger
}

// New builds the Ingress HTTP handler.
func New(opts Options) *Server {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Server{
		cfg:       opts.Config,
		store:     opts.Store,
		runtime:   opts.Runtime,
		google:    opts.Google,
		drive:     opts.Drive,
		version:   opts.Version,
		startedAt: time.Now(),
		log:       log,
	}
}

// Handler returns the router for the panel.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("POST /google/connect", s.handleGoogleConnect)
	mux.HandleFunc("POST /google/forget", s.handleGoogleForget)
	mux.HandleFunc("POST /google/check", s.handleGoogleCheck)
	mux.HandleFunc("GET /", s.handleStatus)
	return mux
}

type statusView struct {
	// BasePath is the Ingress prefix the panel is served under. Form actions
	// have to carry it, since the add-on itself only sees the trailing path.
	BasePath string

	Version         string
	Uptime          string
	Ready           bool
	Checks          []config.Check
	LocalTime       string
	Timezone        string
	Period          string
	PeriodLabel     string
	RolloverDay     int
	DriveFolder     string
	DrivePath       string
	FilenamePreview string
	CaptionPreview  string
	Recipient       string
	Telegram        WorkerState
	PendingCount    int
	Receipts        []receiptView

	Google GoogleView

	// Notice reports the outcome of the last form submission.
	Notice    string
	NoticeErr bool
	NoticeURL string
}

// GoogleView is the Google Drive section of the panel.
type GoogleView struct {
	Configured bool
	Authorized bool
	LinkedAt   string
	Error      string
	AuthURL    string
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
	s.render(w, r, statusView{})
}

// render fills in the whole view and writes the page. The caller only supplies
// the notice fields.
func (s *Server) render(w http.ResponseWriter, r *http.Request, view statusView) {
	now := time.Now().In(s.cfg.Location())
	current := period.For(now, s.cfg.RolloverDay)

	view.BasePath = r.Header.Get("X-Ingress-Path")
	view.Version = s.version
	view.Uptime = formatUptime(time.Since(s.startedAt))
	view.Ready = s.cfg.Ready()
	view.Checks = s.cfg.Checks()
	view.LocalTime = now.Format("2006-01-02 15:04")
	view.Timezone = s.cfg.Timezone
	view.Period = current.String()
	view.PeriodLabel = current.Format("{MONTH} {YYYY}", s.cfg.Locale)
	view.RolloverDay = s.cfg.RolloverDay
	view.DriveFolder = s.cfg.DriveFolderName
	view.DrivePath = fmt.Sprintf("%s/%d", s.cfg.DriveFolderName, current.Year)
	view.FilenamePreview = current.Format(s.cfg.FilenameTemplate, s.cfg.Locale)
	view.CaptionPreview = current.Format(s.cfg.WhatsAppCaption, s.cfg.Locale)
	view.Recipient = s.cfg.WhatsAppRecipient
	view.Telegram = s.runtime.Telegram()
	view.PendingCount = s.store.PendingCount()
	view.Receipts = s.receiptViews()
	view.Google = s.googleView()

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := templates.ExecuteTemplate(w, "status.html", view); err != nil {
		s.log.Error("rendering status page failed", "error", err)
	}
}

// googleView describes the authorization state of the Drive stage.
func (s *Server) googleView() GoogleView {
	if s.google == nil {
		return GoogleView{}
	}

	view := GoogleView{
		Configured: s.google.Configured(),
		Authorized: s.google.Authorized(),
		Error:      s.google.Error(),
	}
	if linked := s.google.LinkedAt(); !linked.IsZero() {
		view.LinkedAt = linked.In(s.cfg.Location()).Format("2006-01-02 15:04")
	}
	if view.Configured {
		url, err := s.google.AuthCodeURL()
		if err != nil {
			s.log.Warn("building the google authorization URL failed", "error", err)
		} else {
			view.AuthURL = url
		}
	}
	return view
}

// handleGoogleConnect exchanges the code the user pasted for a refresh token.
func (s *Server) handleGoogleConnect(w http.ResponseWriter, r *http.Request) {
	if s.google == nil {
		http.NotFound(w, r)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		s.render(w, r, statusView{Notice: "The form could not be read.", NoticeErr: true})
		return
	}

	if err := s.google.Exchange(r.Context(), r.PostFormValue("code")); err != nil {
		s.log.Warn("google authorization failed", "error", err)
		s.render(w, r, statusView{Notice: err.Error(), NoticeErr: true})
		return
	}

	// A fresh authorization may point at another account, whose folder tree
	// has different IDs.
	if s.drive != nil {
		s.drive.ResetCache()
	}
	s.log.Info("google drive authorized")

	s.render(w, r, statusView{Notice: "Google Drive is connected. Receipts confirmed in Telegram are archived from now on."})
}

// handleGoogleForget drops the stored token.
func (s *Server) handleGoogleForget(w http.ResponseWriter, r *http.Request) {
	if s.google == nil {
		http.NotFound(w, r)
		return
	}

	if err := s.google.Forget(); err != nil {
		s.render(w, r, statusView{Notice: err.Error(), NoticeErr: true})
		return
	}
	if s.drive != nil {
		s.drive.ResetCache()
	}
	s.log.Info("google drive authorization forgotten")

	s.render(w, r, statusView{Notice: "The stored authorization was deleted. Files already in Drive are untouched; remove the app from your Google account page to revoke its access as well."})
}

// handleGoogleCheck creates the folder of the current year, which exercises
// the token, the folder tree and the Drive permissions in one go.
func (s *Server) handleGoogleCheck(w http.ResponseWriter, r *http.Request) {
	if s.drive == nil {
		http.NotFound(w, r)
		return
	}

	year := period.For(time.Now().In(s.cfg.Location()), s.cfg.RolloverDay).Year

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	link, err := s.drive.CheckYear(ctx, year)
	if err != nil {
		s.log.Warn("the drive check failed", "error", err)
		s.render(w, r, statusView{Notice: err.Error(), NoticeErr: true})
		return
	}

	s.render(w, r, statusView{
		Notice:    fmt.Sprintf("Drive is reachable and %s/%s is ready.", s.cfg.DriveFolderName, strconv.Itoa(year)),
		NoticeURL: link,
	})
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
			Delivered:  "—",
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
		return "—"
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

	payload := map[string]any{
		"version":        s.version,
		"uptime_seconds": int(time.Since(s.startedAt).Seconds()),
		"configured":     s.cfg.Ready(),
		"telegram":       telegram.Detail,
		"telegram_error": telegram.Err,
		"pending":        s.store.PendingCount(),
		"receipts":       len(s.store.Receipts()),
	}
	if s.google != nil {
		payload["google_configured"] = s.google.Configured()
		payload["google_authorized"] = s.google.Authorized()
		payload["google_error"] = s.google.Error()
	}
	_ = json.NewEncoder(w).Encode(payload)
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
