// Package google implements the OAuth 2.0 flow the add-on uses to reach Google
// Drive on behalf of the user.
//
// Home Assistant runs headless, so the installed-application loopback flow is
// finished by hand: the user opens the consent screen in a browser, Google
// redirects to a local address nothing is listening on, and the user pastes
// that failed URL back into the Ingress panel. Only the authorization code
// travels through the copy and paste, and it is single use.
package google

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultAuthEndpoint  = "https://accounts.google.com/o/oauth2/v2/auth"
	defaultTokenEndpoint = "https://oauth2.googleapis.com/token"

	// DriveFileScope only grants access to the files the add-on itself
	// creates. It is a non-sensitive scope, so the consent screen does not
	// need to go through Google verification.
	DriveFileScope = "https://www.googleapis.com/auth/drive.file"

	// loopbackRedirect is accepted by every Desktop app client without being
	// registered. The port is deliberately unusual: nothing ever answers
	// there, the browser just shows the authorization code in the address bar.
	loopbackRedirect = "http://127.0.0.1:33517"

	// refreshWindow is how long before expiry an access token is renewed.
	refreshWindow = 2 * time.Minute

	// requestTimeout bounds a single call to the token endpoint.
	requestTimeout = 30 * time.Second
)

// Errors callers distinguish.
var (
	// ErrNotConfigured means no OAuth client ID and secret were set.
	ErrNotConfigured = errors.New("google_client_id and google_client_secret are not set")
	// ErrNotAuthorized means nobody has completed the consent flow yet.
	ErrNotAuthorized = errors.New("google drive is not authorized yet")
	// ErrNeedsReauth means the stored refresh token was rejected, usually
	// because access was revoked from the Google account page.
	ErrNeedsReauth = errors.New("google rejected the stored authorization")
)

// Token is what is persisted between restarts. The refresh token is the
// long-lived secret; the access token is cached only to skip a refresh after a
// quick restart.
type Token struct {
	RefreshToken string    `json:"refresh_token"`
	AccessToken  string    `json:"access_token,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	LinkedAt     time.Time `json:"linked_at,omitempty"`
}

// Client holds the OAuth credentials and the stored token.
type Client struct {
	clientID      string
	clientSecret  string
	path          string
	authEndpoint  string
	tokenEndpoint string
	http          *http.Client
	now           func() time.Time

	mu       sync.Mutex
	token    Token
	verifier string
	lastErr  string
}

// Options configures a Client. The endpoint and clock fields exist so tests
// can drive the flow against a local server.
type Options struct {
	ClientID     string
	ClientSecret string
	// Path is the file the token is persisted to.
	Path string

	AuthEndpoint  string
	TokenEndpoint string
	HTTPClient    *http.Client
	Now           func() time.Time
}

// New builds a Client and loads any token stored by a previous run. An
// unreadable token file is reported on the panel instead of being fatal: the
// rest of the add-on has no reason to stop over it, and authorizing again
// overwrites the file.
func New(opts Options) *Client {
	c := &Client{
		clientID:      strings.TrimSpace(opts.ClientID),
		clientSecret:  strings.TrimSpace(opts.ClientSecret),
		path:          opts.Path,
		authEndpoint:  opts.AuthEndpoint,
		tokenEndpoint: opts.TokenEndpoint,
		http:          opts.HTTPClient,
		now:           opts.Now,
	}
	if c.authEndpoint == "" {
		c.authEndpoint = defaultAuthEndpoint
	}
	if c.tokenEndpoint == "" {
		c.tokenEndpoint = defaultTokenEndpoint
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: requestTimeout}
	}
	if c.now == nil {
		c.now = time.Now
	}

	if err := c.load(); err != nil {
		c.token = Token{}
		c.lastErr = err.Error() + "; authorize again from the panel"
	}
	return c
}

// Configured reports whether an OAuth client was set in the add-on options.
func (c *Client) Configured() bool {
	return c.clientID != "" && c.clientSecret != ""
}

// Authorized reports whether a refresh token is stored.
func (c *Client) Authorized() bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.token.RefreshToken != ""
}

// LinkedAt reports when the account was authorized, zero if it never was.
func (c *Client) LinkedAt() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.token.LinkedAt
}

// Error returns the last authorization failure, empty when all is well.
func (c *Client) Error() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.lastErr
}

// AuthCodeURL builds the consent screen URL. The PKCE verifier is generated
// once and reused until an exchange succeeds, so reloading the panel does not
// invalidate a link the user already opened.
func (c *Client) AuthCodeURL() (string, error) {
	if !c.Configured() {
		return "", ErrNotConfigured
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.verifier == "" {
		verifier, err := randomString()
		if err != nil {
			return "", fmt.Errorf("generating the PKCE verifier: %w", err)
		}
		c.verifier = verifier
	}

	challenge := sha256.Sum256([]byte(c.verifier))
	query := url.Values{
		"client_id":             {c.clientID},
		"redirect_uri":          {loopbackRedirect},
		"response_type":         {"code"},
		"scope":                 {DriveFileScope},
		"access_type":           {"offline"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		// Without this Google withholds the refresh token when the user has
		// already authorized the app once.
		"prompt": {"consent"},
	}
	return c.authEndpoint + "?" + query.Encode(), nil
}

// Exchange trades the pasted authorization code for a refresh token. The
// stored token is only replaced once the exchange succeeds.
func (c *Client) Exchange(ctx context.Context, pasted string) error {
	if !c.Configured() {
		return ErrNotConfigured
	}

	code, err := ExtractCode(pasted)
	if err != nil {
		return err
	}

	c.mu.Lock()
	verifier := c.verifier
	c.mu.Unlock()

	form := url.Values{
		"client_id":     {c.clientID},
		"client_secret": {c.clientSecret},
		"code":          {code},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {loopbackRedirect},
	}
	if verifier != "" {
		form.Set("code_verifier", verifier)
	}

	res, err := c.post(ctx, form)
	if err != nil {
		c.setError(err.Error())
		return err
	}
	if res.RefreshToken == "" {
		err := errors.New("google did not return a refresh token; remove RentReport from your account permissions and authorize again")
		c.setError(err.Error())
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.token = Token{
		RefreshToken: res.RefreshToken,
		AccessToken:  res.AccessToken,
		Expiry:       c.expiry(res.ExpiresIn),
		Scope:        res.Scope,
		LinkedAt:     c.now(),
	}
	c.verifier = ""
	c.lastErr = ""

	return c.save()
}

// Token returns a usable access token, refreshing it when needed. The mutex is
// held across the refresh so concurrent callers cannot burn two codes.
func (c *Client) Token(ctx context.Context) (string, error) {
	if !c.Configured() {
		return "", ErrNotConfigured
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.token.RefreshToken == "" {
		return "", ErrNotAuthorized
	}
	if c.token.AccessToken != "" && c.now().Before(c.token.Expiry.Add(-refreshWindow)) {
		return c.token.AccessToken, nil
	}
	return c.refreshLocked(ctx)
}

// refreshLocked renews the access token. The caller must hold the mutex.
func (c *Client) refreshLocked(ctx context.Context) (string, error) {
	res, err := c.post(ctx, url.Values{
		"client_id":     {c.clientID},
		"client_secret": {c.clientSecret},
		"refresh_token": {c.token.RefreshToken},
		"grant_type":    {"refresh_token"},
	})
	if err != nil {
		c.lastErr = err.Error()
		return "", err
	}
	if res.AccessToken == "" {
		err := errors.New("google returned an empty access token")
		c.lastErr = err.Error()
		return "", err
	}

	c.token.AccessToken = res.AccessToken
	c.token.Expiry = c.expiry(res.ExpiresIn)
	if res.RefreshToken != "" {
		// Google normally keeps the original refresh token, but it may hand
		// out a replacement.
		c.token.RefreshToken = res.RefreshToken
	}
	c.lastErr = ""

	if err := c.save(); err != nil {
		// The token works; failing to cache it is not fatal.
		c.lastErr = err.Error()
	}
	return c.token.AccessToken, nil
}

// Forget drops the stored token so the user can authorize a different account.
// Access is not revoked at Google; that is done from the account page.
func (c *Client) Forget() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.token = Token{}
	c.verifier = ""
	c.lastErr = ""

	if err := os.Remove(c.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing the token file: %w", err)
	}
	return nil
}

func (c *Client) setError(message string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.lastErr = message
}

func (c *Client) expiry(expiresIn int64) time.Time {
	if expiresIn <= 0 {
		expiresIn = 3600
	}
	return c.now().Add(time.Duration(expiresIn) * time.Second)
}

// tokenResponse covers both the success and the error shape of the token
// endpoint.
type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int64  `json:"expires_in"`
	Scope            string `json:"scope"`
	TokenType        string `json:"token_type"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// post calls the token endpoint. The client secret travels in the body, never
// in the URL, so transport errors cannot leak it into the log.
func (c *Client) post(ctx context.Context, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("building the token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("calling the google token endpoint: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("reading the token response: %w", err)
	}

	var parsed tokenResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("google returned an unreadable response (HTTP %d)", resp.StatusCode)
	}

	if resp.StatusCode/100 != 2 || parsed.Error != "" {
		return nil, tokenError(resp.StatusCode, parsed)
	}
	return &parsed, nil
}

// tokenError turns an OAuth error payload into something the panel can show.
func tokenError(status int, res tokenResponse) error {
	detail := res.ErrorDescription
	if detail == "" {
		detail = res.Error
	}
	if detail == "" {
		detail = fmt.Sprintf("HTTP %d", status)
	}

	if res.Error == "invalid_grant" {
		return fmt.Errorf("%w: %s. Authorize again from the panel", ErrNeedsReauth, detail)
	}
	return fmt.Errorf("google refused the request: %s", detail)
}

// load reads the persisted token, tolerating a missing file.
func (c *Client) load() error {
	data, err := os.ReadFile(c.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("reading the google token file: %w", err)
	}

	if err := json.Unmarshal(data, &c.token); err != nil {
		return fmt.Errorf("parsing the google token file: %w", err)
	}
	return nil
}

// save writes the token atomically. The caller must hold the mutex.
func (c *Client) save() error {
	data, err := json.MarshalIndent(c.token, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the google token: %w", err)
	}

	// CreateTemp opens the file 0600, which the rename preserves: the refresh
	// token must not be world readable.
	temp, err := os.CreateTemp(filepath.Dir(c.path), ".google-token-*.json")
	if err != nil {
		return fmt.Errorf("creating the temporary token file: %w", err)
	}
	name := temp.Name()

	if _, err := temp.Write(data); err != nil {
		temp.Close()
		os.Remove(name)
		return fmt.Errorf("writing the temporary token file: %w", err)
	}
	if err := temp.Close(); err != nil {
		os.Remove(name)
		return fmt.Errorf("closing the temporary token file: %w", err)
	}
	if err := os.Rename(name, c.path); err != nil {
		os.Remove(name)
		return fmt.Errorf("replacing the token file: %w", err)
	}
	return nil
}

// ExtractCode pulls the authorization code out of whatever the user pasted:
// the whole redirect URL, its query string, or the bare code.
func ExtractCode(pasted string) (string, error) {
	value := strings.TrimSpace(pasted)
	if value == "" {
		return "", errors.New("paste the address bar contents from the page that failed to load")
	}

	if strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") {
		parsed, err := url.Parse(value)
		if err != nil {
			return "", errors.New("that does not look like the redirect URL")
		}
		value = parsed.RawQuery
	}

	if strings.Contains(value, "code=") || strings.Contains(value, "error=") {
		query, err := url.ParseQuery(strings.TrimPrefix(value, "?"))
		if err != nil {
			return "", errors.New("the redirect URL could not be read")
		}
		if failure := query.Get("error"); failure != "" {
			return "", fmt.Errorf("google reported %q instead of an authorization code", failure)
		}
		if code := query.Get("code"); code != "" {
			return code, nil
		}
		return "", errors.New("the redirect URL carries no authorization code")
	}

	if strings.ContainsAny(value, " \t\r\n") {
		return "", errors.New("that does not look like an authorization code")
	}
	// A code copied straight out of the address bar is percent encoded.
	if decoded, err := url.QueryUnescape(value); err == nil {
		value = decoded
	}
	return value, nil
}

// randomString builds a PKCE code verifier.
func randomString() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
