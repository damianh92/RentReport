package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"rentreport/internal/config"
	"rentreport/internal/lang"
	"rentreport/internal/store"
	"rentreport/internal/whatsapp"
)

// TestThePanelRendersInEveryLanguage is what proves the panel has no message
// missing: an unknown key renders as !key!, and the page is walked in every
// state that has text of its own.
func TestThePanelRendersInEveryLanguage(t *testing.T) {
	for _, locale := range lang.Locales() {
		t.Run(locale, func(t *testing.T) {
			states := []struct {
				name   string
				tweak  func(*Options)
				expect string
			}{
				{
					name:   "nothing configured",
					tweak:  func(*Options) {},
					expect: "panel.not_ready",
				},
				{
					name: "waiting to be authorized",
					tweak: func(o *Options) {
						o.Google = &fakeGoogle{configured: true}
						o.WhatsApp = &fakeSession{}
					},
					expect: "panel.google.not_authorized",
				},
				{
					name: "running",
					tweak: func(o *Options) {
						o.Google = &fakeGoogle{configured: true, authorized: true, linkedAt: time.Now()}
						o.WhatsApp = &fakeSession{available: true, status: whatsapp.Status{
							State:  whatsapp.StateLinked,
							Detail: lang.Msg("wa.connected"),
							Phone:  "5491122334455",
						}}
					},
					expect: "panel.google.connected",
				},
			}

			for _, state := range states {
				t.Run(state.name, func(t *testing.T) {
					body := renderPanel(t, locale, state.tweak)

					if missing := untranslated(body); len(missing) > 0 {
						t.Errorf("the page shows %d untranslated keys: %s", len(missing), strings.Join(missing, ", "))
					}
					if want := lang.For(locale).T(state.expect); !strings.Contains(body, firstLine(want)) {
						t.Errorf("the page does not show %q", state.expect)
					}
					if want := `<html lang="` + locale + `"`; !strings.Contains(body, want) {
						t.Errorf("the page is not marked as %s", locale)
					}
				})
			}
		})
	}
}

// TestTheReceiptTableIsTranslated walks the archived receipts, which is the
// one table whose contents come out of the store rather than the catalog.
func TestTheReceiptTableIsTranslated(t *testing.T) {
	delivered := time.Now()

	body := renderPanel(t, "es", func(o *Options) {
		mustAdd(t, o.Store, store.Receipt{
			Period:      "2026-09",
			FileName:    "2026-09 - Rent.jpg",
			Size:        250000,
			ArchivedAt:  time.Now(),
			DeliveredAt: &delivered,
			Status:      store.StatusDelivered,
			DriveURL:    "https://drive.example/1",
		})
		mustAdd(t, o.Store, store.Receipt{
			Period:     "2026-08",
			FileName:   "2026-08 - Rent.jpg",
			ArchivedAt: time.Now(),
			Status:     store.StatusArchived,
		})
	})

	spanish := lang.For("es")
	for _, want := range []string{
		spanish.T("panel.receipt.delivered"),
		spanish.T("panel.receipt.archived"),
		spanish.T("panel.table.period"),
		"2026-09 - Rent.jpg",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the receipt table does not show %q", want)
		}
	}
	if strings.Contains(body, lang.For("es").T("panel.receipts.empty")) {
		t.Error("the table says nothing is archived while showing two receipts")
	}
}

// TestHealthReportsTheLanguage keeps the diagnostic endpoint honest about
// which catalog the add-on is running.
func TestHealthReportsTheLanguage(t *testing.T) {
	server := newTestServer(t, "es", func(*Options) {})

	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health", nil))

	if body := recorder.Body.String(); !strings.Contains(body, `"locale":"es"`) {
		t.Errorf("/health does not report the language: %s", body)
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func renderPanel(t *testing.T, locale string, tweak func(*Options)) string {
	t.Helper()

	server := newTestServer(t, locale, tweak)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("X-Ingress-Path", "/api/hassio_ingress/token")
	server.Handler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	return recorder.Body.String()
}

func newTestServer(t *testing.T, locale string, tweak func(*Options)) *Server {
	t.Helper()

	dir := t.TempDir()
	optionsPath := filepath.Join(dir, "options.json")
	options := `{
		"telegram_token": "test-token",
		"telegram_chat_id": -100123,
		"whatsapp_recipient": "+5491122334455",
		"timezone": "America/Argentina/Buenos_Aires",
		"locale": "` + locale + `"
	}`
	if err := os.WriteFile(optionsPath, []byte(options), 0o600); err != nil {
		t.Fatalf("writing options: %v", err)
	}

	cfg, err := config.Load(optionsPath)
	if err != nil {
		t.Fatalf("loading config: %v", err)
	}
	st, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatalf("opening store: %v", err)
	}

	opts := Options{
		Config:  cfg,
		Store:   st,
		Runtime: NewRuntime(),
		Version: "0.6.0",
	}
	tweak(&opts)

	return New(opts)
}

func mustAdd(t *testing.T, st *store.Store, receipt store.Receipt) {
	t.Helper()

	if err := st.AddReceipt(receipt); err != nil {
		t.Fatalf("AddReceipt: %v", err)
	}
}

// missingMessage matches the marker T leaves behind for a key no catalog has.
var missingMessage = regexp.MustCompile(`!([a-z][a-z0-9_]*(?:\.[a-z0-9_]+)+)!`)

func untranslated(body string) []string {
	var found []string
	for _, match := range missingMessage.FindAllStringSubmatch(body, -1) {
		found = append(found, match[1])
	}
	return found
}

// firstLine keeps a multi line message usable as a substring check.
func firstLine(text string) string {
	if cut := strings.IndexAny(text, "\n<"); cut > 0 {
		return text[:cut]
	}
	return text
}

// ---------------------------------------------------------------------------
// Fakes
// ---------------------------------------------------------------------------

type fakeGoogle struct {
	configured bool
	authorized bool
	linkedAt   time.Time
}

func (f *fakeGoogle) Configured() bool                       { return f.configured }
func (f *fakeGoogle) Authorized() bool                       { return f.authorized }
func (f *fakeGoogle) LinkedAt() time.Time                    { return f.linkedAt }
func (f *fakeGoogle) Error() string                          { return "" }
func (f *fakeGoogle) AuthCodeURL() (string, error)           { return "https://accounts.example/auth", nil }
func (f *fakeGoogle) Exchange(context.Context, string) error { return nil }
func (f *fakeGoogle) Forget() error                          { return nil }

type fakeSession struct {
	available bool
	status    whatsapp.Status
}

func (f *fakeSession) Available() bool              { return f.available }
func (f *fakeSession) Reason() lang.Ref             { return lang.Msg("stage.whatsapp.not_linked") }
func (f *fakeSession) Status() whatsapp.Status      { return f.status }
func (f *fakeSession) Link() error                  { return nil }
func (f *fakeSession) Unlink(context.Context) error { return nil }
