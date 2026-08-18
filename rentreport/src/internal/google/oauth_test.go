package google

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeEndpoint stands in for the Google token endpoint and records what it was
// asked for.
type fakeEndpoint struct {
	server *httptest.Server
	forms  []url.Values
	status int
	body   map[string]any
}

func newFakeEndpoint(t *testing.T) *fakeEndpoint {
	t.Helper()

	fake := &fakeEndpoint{status: http.StatusOK}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parsing the token request: %v", err)
		}
		fake.forms = append(fake.forms, r.PostForm)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(fake.status)
		_ = json.NewEncoder(w).Encode(fake.body)
	}))
	t.Cleanup(fake.server.Close)

	return fake
}

func newTestClient(t *testing.T, fake *fakeEndpoint, now func() time.Time) *Client {
	t.Helper()

	return New(Options{
		ClientID:      "client-id",
		ClientSecret:  "client-secret",
		Path:          filepath.Join(t.TempDir(), "google_token.json"),
		TokenEndpoint: fake.server.URL,
		Now:           now,
	})
}

func TestAuthCodeURLCarriesTheScopeAndPKCE(t *testing.T) {
	client := newTestClient(t, newFakeEndpoint(t), nil)

	raw, err := client.AuthCodeURL()
	if err != nil {
		t.Fatalf("AuthCodeURL: %v", err)
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parsing the authorization URL: %v", err)
	}
	query := parsed.Query()

	if got := query.Get("scope"); got != DriveFileScope {
		t.Errorf("scope = %q, want %q", got, DriveFileScope)
	}
	if got := query.Get("access_type"); got != "offline" {
		t.Errorf("access_type = %q, want offline: without it Google issues no refresh token", got)
	}
	if got := query.Get("prompt"); got != "consent" {
		t.Errorf("prompt = %q, want consent", got)
	}
	if query.Get("code_challenge") == "" || query.Get("code_challenge_method") != "S256" {
		t.Errorf("the URL carries no PKCE challenge: %v", query)
	}

	// Reloading the panel must not invalidate a link the user already opened.
	again, err := client.AuthCodeURL()
	if err != nil {
		t.Fatalf("AuthCodeURL: %v", err)
	}
	if again != raw {
		t.Error("the authorization URL changed between renders, which would break a link already opened")
	}
}

func TestExchangeStoresTheRefreshToken(t *testing.T) {
	fake := newFakeEndpoint(t)
	fake.body = map[string]any{
		"access_token":  "access-1",
		"refresh_token": "refresh-1",
		"expires_in":    3600,
		"scope":         DriveFileScope,
	}

	client := newTestClient(t, fake, nil)
	if _, err := client.AuthCodeURL(); err != nil {
		t.Fatalf("AuthCodeURL: %v", err)
	}

	if err := client.Exchange(context.Background(), "http://127.0.0.1:33517/?code=4%2Fabc&scope=x"); err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	if len(fake.forms) != 1 {
		t.Fatalf("token endpoint called %d times, want 1", len(fake.forms))
	}
	form := fake.forms[0]
	if got := form.Get("code"); got != "4/abc" {
		t.Errorf("code = %q, want the decoded 4/abc", got)
	}
	if form.Get("grant_type") != "authorization_code" || form.Get("code_verifier") == "" {
		t.Errorf("unexpected exchange form: %v", form)
	}

	if !client.Authorized() {
		t.Error("the client reports itself unauthorized after a successful exchange")
	}
	if client.LinkedAt().IsZero() {
		t.Error("the link time was not recorded")
	}

	// The refresh token has to survive a restart, and only the add-on may
	// read it.
	info, err := os.Stat(client.path)
	if err != nil {
		t.Fatalf("the token file was not written: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("token file mode = %v, want 0600", perm)
	}

	reloaded := New(Options{ClientID: "client-id", ClientSecret: "client-secret", Path: client.path})
	if !reloaded.Authorized() {
		t.Error("the stored token was not loaded on the next start")
	}
}

func TestExchangeWithoutARefreshTokenIsRejected(t *testing.T) {
	fake := newFakeEndpoint(t)
	fake.body = map[string]any{"access_token": "access-1", "expires_in": 3600}

	client := newTestClient(t, fake, nil)

	err := client.Exchange(context.Background(), "4/abc")
	if err == nil {
		t.Fatal("an exchange without a refresh token was accepted, so the add-on would stop working in an hour")
	}
	if client.Authorized() {
		t.Error("the client considers itself authorized after a failed exchange")
	}
}

func TestTokenRefreshesOnlyWhenNeeded(t *testing.T) {
	fake := newFakeEndpoint(t)
	fake.body = map[string]any{"access_token": "access-1", "refresh_token": "refresh-1", "expires_in": 3600}

	now := time.Date(2026, time.August, 18, 10, 0, 0, 0, time.UTC)
	client := newTestClient(t, fake, func() time.Time { return now })

	if err := client.Exchange(context.Background(), "4/abc"); err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	token, err := client.Token(context.Background())
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if token != "access-1" {
		t.Errorf("token = %q, want the cached access-1", token)
	}
	if len(fake.forms) != 1 {
		t.Errorf("the cached token was refreshed anyway: %d calls", len(fake.forms))
	}

	// Move past the expiry and the client has to renew it.
	fake.body = map[string]any{"access_token": "access-2", "expires_in": 3600}
	now = now.Add(2 * time.Hour)

	token, err = client.Token(context.Background())
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if token != "access-2" {
		t.Errorf("token = %q, want the refreshed access-2", token)
	}
	if len(fake.forms) != 2 {
		t.Fatalf("token endpoint called %d times, want 2", len(fake.forms))
	}
	if got := fake.forms[1].Get("grant_type"); got != "refresh_token" {
		t.Errorf("grant_type = %q, want refresh_token", got)
	}
	if got := fake.forms[1].Get("refresh_token"); got != "refresh-1" {
		t.Errorf("refresh_token = %q, want the stored refresh-1", got)
	}
}

func TestRevokedAuthorizationAsksForANewOne(t *testing.T) {
	fake := newFakeEndpoint(t)
	fake.body = map[string]any{"access_token": "access-1", "refresh_token": "refresh-1", "expires_in": 3600}

	now := time.Date(2026, time.August, 18, 10, 0, 0, 0, time.UTC)
	client := newTestClient(t, fake, func() time.Time { return now })

	if err := client.Exchange(context.Background(), "4/abc"); err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	fake.status = http.StatusBadRequest
	fake.body = map[string]any{"error": "invalid_grant", "error_description": "Token has been expired or revoked."}
	now = now.Add(2 * time.Hour)

	_, err := client.Token(context.Background())
	if !errors.Is(err, ErrNeedsReauth) {
		t.Fatalf("error = %v, want ErrNeedsReauth so the panel can tell the user what to do", err)
	}
	if client.Error() == "" {
		t.Error("the failure was not recorded for the panel")
	}
}

func TestForgetDropsTheStoredToken(t *testing.T) {
	fake := newFakeEndpoint(t)
	fake.body = map[string]any{"access_token": "access-1", "refresh_token": "refresh-1", "expires_in": 3600}

	client := newTestClient(t, fake, nil)
	if err := client.Exchange(context.Background(), "4/abc"); err != nil {
		t.Fatalf("Exchange: %v", err)
	}

	if err := client.Forget(); err != nil {
		t.Fatalf("Forget: %v", err)
	}
	if client.Authorized() {
		t.Error("the client is still authorized after Forget")
	}
	if _, err := os.Stat(client.path); !os.IsNotExist(err) {
		t.Error("the token file survived Forget")
	}
	if _, err := client.Token(context.Background()); !errors.Is(err, ErrNotAuthorized) {
		t.Errorf("error = %v, want ErrNotAuthorized", err)
	}
}

func TestAnUnreadableTokenFileIsNotFatal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "google_token.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	client := New(Options{ClientID: "id", ClientSecret: "secret", Path: path})
	if client.Authorized() {
		t.Error("a corrupt token file was read as an authorization")
	}
	if client.Error() == "" {
		t.Error("the corrupt token file is not reported on the panel")
	}
}

func TestExtractCode(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"the whole redirect URL", "http://127.0.0.1:33517/?code=4%2F0AbCd&scope=drive.file", "4/0AbCd"},
		{"just the query string", "code=4%2F0AbCd&scope=x", "4/0AbCd"},
		{"the bare code", "4/0AbCd", "4/0AbCd"},
		{"a percent encoded bare code", "4%2F0AbCd", "4/0AbCd"},
		{"surrounding whitespace", "  4/0AbCd\n", "4/0AbCd"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExtractCode(tc.input)
			if err != nil {
				t.Fatalf("ExtractCode(%q): %v", tc.input, err)
			}
			if got != tc.want {
				t.Errorf("ExtractCode(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}

	failures := []struct {
		name  string
		input string
	}{
		{"empty", "   "},
		{"a denied consent screen", "http://127.0.0.1:33517/?error=access_denied"},
		{"the wrong text entirely", "I clicked the link but nothing happened"},
	}
	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := ExtractCode(tc.input); err == nil {
				t.Errorf("ExtractCode(%q) = %q, want an error", tc.input, got)
			}
		})
	}
}

func TestNotConfiguredIsReported(t *testing.T) {
	client := New(Options{Path: filepath.Join(t.TempDir(), "token.json")})

	if client.Configured() {
		t.Error("a client without an ID and secret reports itself configured")
	}
	if _, err := client.AuthCodeURL(); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("AuthCodeURL error = %v, want ErrNotConfigured", err)
	}
	if err := client.Exchange(context.Background(), "4/abc"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Exchange error = %v, want ErrNotConfigured", err)
	}
}

func TestTheClientSecretStaysOutOfErrors(t *testing.T) {
	fake := newFakeEndpoint(t)
	fake.status = http.StatusBadRequest
	fake.body = map[string]any{"error": "invalid_client"}

	client := newTestClient(t, fake, nil)

	err := client.Exchange(context.Background(), "4/abc")
	if err == nil {
		t.Fatal("Exchange succeeded, want a failure")
	}
	if strings.Contains(err.Error(), "client-secret") {
		t.Errorf("the client secret leaked into an error the panel and the log show: %v", err)
	}
}
