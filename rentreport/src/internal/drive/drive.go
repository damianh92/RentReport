// Package drive archives rent receipts in Google Drive.
//
// The add-on only ever holds the drive.file scope, which means it can see the
// files and folders it created itself and nothing else. The folder tree is
// therefore always created by the add-on: a folder the user made by hand in
// the Drive web UI is invisible here, even when the name matches.
package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"rentreport/internal/bot"
	"rentreport/internal/google"
	"rentreport/internal/lang"
)

const (
	defaultAPIBase    = "https://www.googleapis.com/drive/v3"
	defaultUploadBase = "https://www.googleapis.com/upload/drive/v3"

	folderMIME = "application/vnd.google-apps.folder"

	// rootAlias is what the Drive API calls the top of My Drive.
	rootAlias = "root"

	// requestTimeout covers an upload of up to the 25 MB Telegram allows.
	requestTimeout = 3 * time.Minute

	// maxErrorBody bounds how much of a failed response is read back.
	maxErrorBody = 32 << 10

	// maxDownloadSize matches what Telegram accepts, which is the largest a
	// receipt can have been.
	maxDownloadSize = 25 << 20
)

// TokenSource hands out access tokens for the Drive API.
type TokenSource interface {
	Configured() bool
	Authorized() bool
	Token(ctx context.Context) (string, error)
}

// FolderCache remembers which Drive folder was created for which path.
// Remembering the ID rather than the name is what lets the user move or rename
// the folder in the Drive web UI without the add-on losing track of it.
type FolderCache interface {
	FolderID(path string) (string, bool)
	RememberFolder(path, id string) error
	ForgetFolders() error
}

// Service implements the archive stage of the receipt pipeline.
type Service struct {
	tokens     TokenSource
	rootFolder string
	apiBase    string
	uploadBase string
	http       *http.Client
	log        *slog.Logger
	cache      FolderCache

	// folders holds the folder IDs already resolved in this run, keyed by
	// path. An entry here has been verified, so it is used as is.
	mu      sync.Mutex
	folders map[string]string
}

// Options configures a Service. The endpoint fields exist so tests can point
// the service at a local server.
type Options struct {
	Tokens     TokenSource
	RootFolder string
	Logger     *slog.Logger
	// Cache persists resolved folder IDs across restarts. Optional; without
	// it the folders are looked up by name on every start.
	Cache FolderCache

	APIBase    string
	UploadBase string
	HTTPClient *http.Client
}

// New builds a Drive service.
func New(opts Options) *Service {
	s := &Service{
		tokens:     opts.Tokens,
		rootFolder: strings.TrimSpace(opts.RootFolder),
		apiBase:    opts.APIBase,
		uploadBase: opts.UploadBase,
		http:       opts.HTTPClient,
		log:        opts.Logger,
		cache:      opts.Cache,
		folders:    map[string]string{},
	}
	if s.rootFolder == "" {
		s.rootFolder = "Rent Receipts"
	}
	if s.apiBase == "" {
		s.apiBase = defaultAPIBase
	}
	if s.uploadBase == "" {
		s.uploadBase = defaultUploadBase
	}
	if s.http == nil {
		s.http = &http.Client{Timeout: requestTimeout}
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	return s
}

// Available reports whether a receipt can be uploaded right now.
func (s *Service) Available() bool {
	return s.tokens.Configured() && s.tokens.Authorized()
}

// Reason explains an unavailable service in words the user can act on.
func (s *Service) Reason() lang.Ref {
	switch {
	case !s.tokens.Configured():
		return lang.Msg("stage.drive.not_configured")
	case !s.tokens.Authorized():
		return lang.Msg("stage.drive.not_authorized")
	default:
		return lang.Ref{}
	}
}

// ResetCache drops the cached folder IDs. It runs when the authorization
// changes, since another account has a different folder tree.
func (s *Service) ResetCache() {
	s.mu.Lock()
	s.folders = map[string]string{}
	cache := s.cache
	s.mu.Unlock()

	if cache != nil {
		if err := cache.ForgetFolders(); err != nil {
			s.log.Warn("could not forget the remembered drive folders", "error", err)
		}
	}
}

// Archive uploads the files of a receipt to <root folder>/<year>/. Archiving
// a period again replaces its files instead of piling up duplicates.
func (s *Service) Archive(ctx context.Context, set bot.ArchiveSet) ([]bot.ArchiveResult, error) {
	if !s.Available() {
		return nil, &lang.Error{Ref: s.Reason()}
	}

	year := set.Period
	if index := strings.Index(year, "-"); index > 0 {
		year = year[:index]
	}

	folderID, _, err := s.EnsureFolder(ctx, year)
	if err != nil {
		return nil, err
	}

	results := make([]bot.ArchiveResult, 0, len(set.Attachments))
	keep := map[string]bool{}
	for _, attachment := range set.Attachments {
		file, err := s.store(ctx, folderID, attachment)
		if err != nil {
			return nil, err
		}
		keep[file.ID] = true
		results = append(results, bot.ArchiveResult{FileID: file.ID, URL: file.WebViewLink})
	}

	// A receipt sent again in another format, or with fewer pages, leaves
	// files behind under the same period. Trashing them keeps the folder
	// honest, and trashed files can still be restored from Drive.
	s.trashSupersededFiles(ctx, folderID, set.BaseName, keep)

	return results, nil
}

// store uploads one file, replacing the content of a file that already has
// its name.
func (s *Service) store(ctx context.Context, folderID string, attachment bot.Attachment) (*fileResource, error) {
	existing, err := s.findFile(ctx, folderID, attachment.FileName)
	if err != nil {
		return nil, err
	}

	if existing != nil {
		file, err := s.updateContent(ctx, existing.ID, attachment)
		if err != nil {
			return nil, err
		}
		s.log.Info("replaced the receipt already in drive", "file_id", file.ID, "name", attachment.FileName)
		return file, nil
	}

	file, err := s.createFile(ctx, folderID, attachment)
	if err != nil {
		return nil, err
	}
	s.log.Info("uploaded the receipt to drive", "file_id", file.ID, "name", attachment.FileName)
	return file, nil
}

// Fetch downloads a receipt that was archived earlier. It is what /resend
// uses: the bytes are read back from Drive instead of being kept around.
func (s *Service) Fetch(ctx context.Context, fileID string) ([]byte, error) {
	if !s.Available() {
		return nil, &lang.Error{Ref: s.Reason()}
	}

	token, err := s.tokens.Token(ctx)
	if err != nil {
		return nil, err
	}

	endpoint := s.apiBase + "/files/" + url.PathEscape(fileID) + "?alt=media&supportsAllDrives=true"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("building the drive request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("downloading the receipt from drive: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode/100 != 2 {
		return nil, apiError(resp)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadSize))
	if err != nil {
		return nil, fmt.Errorf("reading the receipt from drive: %w", err)
	}
	return data, nil
}

// EnsureFolder resolves <root path>/<year>, creating every level that is
// missing, and returns the ID and the Drive link of the last one. The root
// path may be nested, as in "Documents/Rent/Receipts".
func (s *Service) EnsureFolder(ctx context.Context, year string) (string, string, error) {
	parent, link, path := rootAlias, "", ""

	for _, segment := range append(splitPath(s.rootFolder), year) {
		if path == "" {
			path = segment
		} else {
			path += "/" + segment
		}

		id, folderLink, err := s.folder(ctx, parent, segment, path)
		if err != nil {
			return "", "", err
		}
		parent, link = id, folderLink
	}
	return parent, link, nil
}

// CheckYear is what the panel calls to verify the whole path end to end.
func (s *Service) CheckYear(ctx context.Context, year int) (string, error) {
	if !s.Available() {
		return "", &lang.Error{Ref: s.Reason()}
	}
	_, link, err := s.EnsureFolder(ctx, strconv.Itoa(year))
	return link, err
}

// folder resolves one level of the path: the remembered ID when it still
// exists, otherwise a folder of that name inside the parent, otherwise a newly
// created one.
func (s *Service) folder(ctx context.Context, parentID, name, path string) (string, string, error) {
	if id, ok := s.resolved(path); ok {
		return id, folderLink(id), nil
	}

	if id, ok := s.remembered(path); ok {
		alive, err := s.exists(ctx, id)
		if err != nil {
			return "", "", fmt.Errorf("checking the %q folder: %w", path, err)
		}
		if alive {
			s.remember(path, id)
			return id, folderLink(id), nil
		}
		s.log.Info("the remembered drive folder is gone, creating it again", "path", path)
	}

	query := fmt.Sprintf("mimeType = %s and name = %s and %s in parents and trashed = false",
		quote(folderMIME), quote(name), quote(parentID))

	var list fileList
	endpoint := s.apiBase + "/files?" + url.Values{
		"q":                         {query},
		"fields":                    {"files(id,name,webViewLink)"},
		"spaces":                    {"drive"},
		"pageSize":                  {"10"},
		"supportsAllDrives":         {"true"},
		"includeItemsFromAllDrives": {"true"},
	}.Encode()

	if err := s.do(ctx, http.MethodGet, endpoint, "", nil, &list); err != nil {
		return "", "", fmt.Errorf("looking up the %q folder: %w", name, err)
	}

	if len(list.Files) > 0 {
		found := list.Files[0]
		s.remember(path, found.ID)
		return found.ID, linkOr(found), nil
	}

	metadata, err := json.Marshal(fileResource{
		Name:     name,
		MIMEType: folderMIME,
		Parents:  []string{parentID},
	})
	if err != nil {
		return "", "", err
	}

	var created fileResource
	endpoint = s.apiBase + "/files?fields=id,name,webViewLink&supportsAllDrives=true"
	if err := s.do(ctx, http.MethodPost, endpoint, "application/json; charset=UTF-8", bytes.NewReader(metadata), &created); err != nil {
		return "", "", fmt.Errorf("creating the %q folder: %w", name, err)
	}

	s.log.Info("created a drive folder", "path", path, "id", created.ID)
	s.remember(path, created.ID)
	return created.ID, linkOr(created), nil
}

// resolved reports a folder already verified in this run.
func (s *Service) resolved(path string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id, ok := s.folders[path]
	return id, ok
}

// remembered reports a folder recorded by an earlier run, which still has to
// be verified.
func (s *Service) remembered(path string) (string, bool) {
	if s.cache == nil {
		return "", false
	}
	return s.cache.FolderID(path)
}

func (s *Service) remember(path, id string) {
	s.mu.Lock()
	s.folders[path] = id
	cache := s.cache
	s.mu.Unlock()

	if cache != nil {
		if err := cache.RememberFolder(path, id); err != nil {
			s.log.Warn("could not remember the drive folder", "path", path, "error", err)
		}
	}
}

// exists reports whether a folder is still there and out of the trash. A
// network failure is returned as an error rather than a false, so a blip never
// makes the add-on create a duplicate folder.
func (s *Service) exists(ctx context.Context, id string) (bool, error) {
	var file fileResource
	endpoint := s.apiBase + "/files/" + url.PathEscape(id) + "?fields=id,trashed&supportsAllDrives=true"

	if err := s.do(ctx, http.MethodGet, endpoint, "", nil, &file); err != nil {
		switch statusOf(err) {
		case http.StatusNotFound, http.StatusForbidden:
			return false, nil
		default:
			return false, err
		}
	}
	return !file.Trashed, nil
}

// splitPath turns "Documents/Rent" into the folder levels to walk.
func splitPath(value string) []string {
	segments := make([]string, 0, 4)
	for _, segment := range strings.Split(value, "/") {
		segment = strings.TrimSpace(segment)
		if segment == "" || segment == "." || segment == ".." {
			continue
		}
		segments = append(segments, segment)
	}
	return segments
}

// findFile returns the file with that exact name in the folder, if any.
func (s *Service) findFile(ctx context.Context, folderID, name string) (*fileResource, error) {
	query := fmt.Sprintf("name = %s and %s in parents and trashed = false", quote(name), quote(folderID))

	var list fileList
	endpoint := s.apiBase + "/files?" + url.Values{
		"q":                 {query},
		"fields":            {"files(id,name,webViewLink)"},
		"spaces":            {"drive"},
		"pageSize":          {"10"},
		"supportsAllDrives": {"true"},
	}.Encode()

	if err := s.do(ctx, http.MethodGet, endpoint, "", nil, &list); err != nil {
		return nil, fmt.Errorf("looking for %q in drive: %w", name, err)
	}
	if len(list.Files) == 0 {
		return nil, nil
	}
	return &list.Files[0], nil
}

// createFile uploads a new file with a single multipart request.
func (s *Service) createFile(ctx context.Context, folderID string, attachment bot.Attachment) (*fileResource, error) {
	body, contentType, err := multipartBody(fileResource{
		Name:     attachment.FileName,
		MIMEType: attachment.MIMEType,
		Parents:  []string{folderID},
	}, attachment)
	if err != nil {
		return nil, err
	}

	var created fileResource
	endpoint := s.uploadBase + "/files?uploadType=multipart&fields=id,name,webViewLink&supportsAllDrives=true"
	if err := s.do(ctx, http.MethodPost, endpoint, contentType, bytes.NewReader(body), &created); err != nil {
		return nil, fmt.Errorf("uploading %q to drive: %w", attachment.FileName, err)
	}
	return &created, nil
}

// updateContent replaces the bytes of a file that is already there, which
// keeps its Drive link and its sharing settings.
func (s *Service) updateContent(ctx context.Context, fileID string, attachment bot.Attachment) (*fileResource, error) {
	var updated fileResource
	endpoint := s.uploadBase + "/files/" + url.PathEscape(fileID) + "?uploadType=media&fields=id,name,webViewLink&supportsAllDrives=true"

	if err := s.do(ctx, http.MethodPatch, endpoint, attachment.MIMEType, bytes.NewReader(attachment.Data), &updated); err != nil {
		return nil, fmt.Errorf("replacing %q in drive: %w", attachment.FileName, err)
	}
	return &updated, nil
}

// trashSupersededFiles moves aside earlier receipt files of the same period
// that the latest receipt did not write: another extension, or a page that
// the new receipt no longer has. Failures are logged and ignored: the receipt
// is already archived, tidying up is a bonus.
func (s *Service) trashSupersededFiles(ctx context.Context, folderID, base string, keep map[string]bool) {
	if base == "" {
		return
	}

	query := fmt.Sprintf("name contains %s and %s in parents and trashed = false", quote(base), quote(folderID))

	var list fileList
	endpoint := s.apiBase + "/files?" + url.Values{
		"q":                 {query},
		"fields":            {"files(id,name)"},
		"spaces":            {"drive"},
		"pageSize":          {"25"},
		"supportsAllDrives": {"true"},
	}.Encode()

	if err := s.do(ctx, http.MethodGet, endpoint, "", nil, &list); err != nil {
		s.log.Debug("could not look for superseded receipts", "error", err)
		return
	}

	for _, file := range list.Files {
		if keep[file.ID] || file.MIMEType == folderMIME {
			continue
		}
		payload := []byte(`{"trashed":true}`)
		endpoint := s.apiBase + "/files/" + url.PathEscape(file.ID) + "?supportsAllDrives=true"
		if err := s.do(ctx, http.MethodPatch, endpoint, "application/json; charset=UTF-8", bytes.NewReader(payload), nil); err != nil {
			s.log.Warn("could not trash a superseded receipt", "name", file.Name, "error", err)
			continue
		}
		s.log.Info("moved a superseded receipt to the drive trash", "name", file.Name, "id", file.ID)
	}
}

// do runs one authenticated Drive request and decodes the response.
func (s *Service) do(ctx context.Context, method, endpoint, contentType string, body io.Reader, out any) error {
	token, err := s.tokens.Token(ctx)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return fmt.Errorf("building the drive request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("calling the drive api: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode/100 != 2 {
		return apiError(resp)
	}
	if out == nil {
		io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBody))
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("reading the drive response: %w", err)
	}
	return nil
}

// apiErr carries the HTTP status alongside the message, so a caller can tell
// "this folder is gone" from "Drive is unreachable".
type apiErr struct {
	status int
	err    error
}

func (e *apiErr) Error() string { return e.err.Error() }
func (e *apiErr) Unwrap() error { return e.err }

// statusOf reports the HTTP status behind an error, zero when it was not an
// API response.
func statusOf(err error) int {
	var api *apiErr
	if errors.As(err, &api) {
		return api.status
	}
	return 0
}

// apiError turns a Drive failure into a message that names the cause.
func apiError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))

	var envelope struct {
		Error struct {
			Message string `json:"message"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)

	message := strings.TrimSpace(envelope.Error.Message)
	if message == "" {
		message = strings.TrimSpace(string(body))
	}
	if message == "" {
		message = http.StatusText(resp.StatusCode)
	}

	reason := ""
	if len(envelope.Error.Errors) > 0 {
		reason = envelope.Error.Errors[0].Reason
	}

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return &apiErr{resp.StatusCode, fmt.Errorf("%w: drive rejected the access token (%s)", google.ErrNeedsReauth, message)}
	case reason == "storageQuotaExceeded":
		return &apiErr{resp.StatusCode, fmt.Errorf("the google account is out of storage: %s", message)}
	default:
		return &apiErr{resp.StatusCode, fmt.Errorf("drive returned HTTP %d: %s", resp.StatusCode, message)}
	}
}

// multipartBody builds the multipart/related payload the Drive upload
// endpoint expects: the metadata as JSON, then the raw bytes.
func multipartBody(metadata fileResource, attachment bot.Attachment) ([]byte, string, error) {
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return nil, "", err
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	part, err := writer.CreatePart(textproto.MIMEHeader{
		"Content-Type": {"application/json; charset=UTF-8"},
	})
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(encoded); err != nil {
		return nil, "", err
	}

	contentType := attachment.MIMEType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	part, err = writer.CreatePart(textproto.MIMEHeader{"Content-Type": {contentType}})
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(attachment.Data); err != nil {
		return nil, "", err
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}

	return buf.Bytes(), "multipart/related; boundary=" + writer.Boundary(), nil
}

// fileResource is the slice of the Drive file resource the add-on uses.
type fileResource struct {
	ID          string   `json:"id,omitempty"`
	Name        string   `json:"name,omitempty"`
	MIMEType    string   `json:"mimeType,omitempty"`
	Parents     []string `json:"parents,omitempty"`
	WebViewLink string   `json:"webViewLink,omitempty"`
	Trashed     bool     `json:"trashed,omitempty"`
}

type fileList struct {
	Files []fileResource `json:"files"`
}

func linkOr(file fileResource) string {
	if file.WebViewLink != "" {
		return file.WebViewLink
	}
	return folderLink(file.ID)
}

func folderLink(id string) string {
	if id == "" {
		return ""
	}
	return "https://drive.google.com/drive/folders/" + id
}

// quote renders a value for the Drive query language, which uses single
// quoted strings with backslash escapes.
func quote(value string) string {
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `\'`)
	return "'" + escaped + "'"
}

// Compile time guard: the service must satisfy the pipeline stage.
var _ bot.Archiver = (*Service)(nil)
