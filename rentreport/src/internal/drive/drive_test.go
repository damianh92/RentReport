package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"rentreport/internal/bot"
	"rentreport/internal/google"

	"rentreport/internal/lang"
)

// ---------------------------------------------------------------------------
// A fake Drive, small enough to reason about and strict about what it is asked
// ---------------------------------------------------------------------------

type fakeFile struct {
	id       string
	name     string
	mimeType string
	parent   string
	trashed  bool
	data     []byte
}

type fakeDrive struct {
	server *httptest.Server

	mu       sync.Mutex
	files    map[string]*fakeFile
	sequence int
	calls    []string
	// failNext makes the next request of that method and path fail.
	failStatus map[string]int
}

var (
	reName     = regexp.MustCompile(`name = '((?:[^'\\]|\\.)*)'`)
	reContains = regexp.MustCompile(`name contains '((?:[^'\\]|\\.)*)'`)
	reParent   = regexp.MustCompile(`'((?:[^'\\]|\\.)*)' in parents`)
	reMIME     = regexp.MustCompile(`mimeType = '((?:[^'\\]|\\.)*)'`)
)

func newFakeDrive(t *testing.T) *fakeDrive {
	t.Helper()

	fake := &fakeDrive{
		files:      map[string]*fakeFile{},
		failStatus: map[string]int{},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/drive/v3/files", fake.handleCollection)
	mux.HandleFunc("/drive/v3/files/", fake.handleItem)
	mux.HandleFunc("/upload/drive/v3/files", fake.handleUpload)
	mux.HandleFunc("/upload/drive/v3/files/", fake.handleMedia)

	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.record(r)
		if status, ok := fake.failure(r); ok {
			http.Error(w, `{"error":{"message":"boom"}}`, status)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, `{"error":{"message":"missing token"}}`, http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(fake.server.Close)

	return fake
}

func (f *fakeDrive) record(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
}

func (f *fakeDrive) failure(r *http.Request) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	status, ok := f.failStatus[r.Method+" "+r.URL.Path]
	return status, ok
}

// callsMatching counts the recorded requests containing a fragment.
func (f *fakeDrive) callsMatching(fragment string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	count := 0
	for _, call := range f.calls {
		if strings.Contains(call, fragment) {
			count++
		}
	}
	return count
}

func (f *fakeDrive) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls = nil
}

func (f *fakeDrive) add(file *fakeFile) *fakeFile {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.sequence++
	if file.id == "" {
		file.id = fmt.Sprintf("id-%d", f.sequence)
	}
	f.files[file.id] = file
	return file
}

func (f *fakeDrive) byName(t *testing.T, name string) *fakeFile {
	t.Helper()

	f.mu.Lock()
	defer f.mu.Unlock()

	for _, file := range f.files {
		if file.name == name {
			return file
		}
	}
	t.Fatalf("no file named %q in the fake drive", name)
	return nil
}

// handleCollection serves the list and the metadata-only create.
func (f *fakeDrive) handleCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		f.list(w, r.URL.Query().Get("q"))
	case http.MethodPost:
		var body fileResource
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		parent := ""
		if len(body.Parents) > 0 {
			parent = body.Parents[0]
		}
		created := f.add(&fakeFile{name: body.Name, mimeType: body.MIMEType, parent: parent})
		writeFile(w, created)
	default:
		http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
	}
}

// handleItem serves the existence check and the trash update.
func (f *fakeDrive) handleItem(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")

	f.mu.Lock()
	file, ok := f.files[id]
	f.mu.Unlock()
	if !ok {
		http.Error(w, `{"error":{"message":"File not found"}}`, http.StatusNotFound)
		return
	}

	if r.Method == http.MethodPatch {
		var body struct {
			Trashed bool `json:"trashed"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		file.trashed = body.Trashed
		f.mu.Unlock()
	}
	writeFile(w, file)
}

// handleUpload accepts the multipart create.
func (f *fakeDrive) handleUpload(w http.ResponseWriter, r *http.Request) {
	metadata, data, err := readMultipart(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	parent := ""
	if len(metadata.Parents) > 0 {
		parent = metadata.Parents[0]
	}
	created := f.add(&fakeFile{name: metadata.Name, mimeType: metadata.MIMEType, parent: parent, data: data})
	writeFile(w, created)
}

// handleMedia accepts the content replacement of an existing file.
func (f *fakeDrive) handleMedia(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/upload/drive/v3/files/")

	f.mu.Lock()
	file, ok := f.files[id]
	f.mu.Unlock()
	if !ok {
		http.Error(w, `{"error":{"message":"File not found"}}`, http.StatusNotFound)
		return
	}

	data, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	f.mu.Lock()
	file.data = data
	file.mimeType = r.Header.Get("Content-Type")
	f.mu.Unlock()

	writeFile(w, file)
}

func (f *fakeDrive) list(w http.ResponseWriter, query string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	name := capture(reName, query)
	contains := capture(reContains, query)
	parent := capture(reParent, query)
	mimeType := capture(reMIME, query)

	list := fileList{}
	for _, file := range f.files {
		switch {
		case file.trashed,
			name != "" && file.name != name,
			contains != "" && !strings.Contains(file.name, contains),
			parent != "" && file.parent != parent,
			mimeType != "" && file.mimeType != mimeType:
			continue
		}
		list.Files = append(list.Files, resourceOf(file))
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(list)
}

func capture(pattern *regexp.Regexp, query string) string {
	match := pattern.FindStringSubmatch(query)
	if match == nil {
		return ""
	}
	value := strings.ReplaceAll(match[1], `\'`, `'`)
	return strings.ReplaceAll(value, `\\`, `\`)
}

func resourceOf(file *fakeFile) fileResource {
	return fileResource{
		ID:          file.id,
		Name:        file.name,
		MIMEType:    file.mimeType,
		Trashed:     file.trashed,
		WebViewLink: "https://drive.google.com/file/d/" + file.id + "/view",
	}
}

func writeFile(w http.ResponseWriter, file *fakeFile) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resourceOf(file))
}

func readMultipart(r *http.Request) (fileResource, []byte, error) {
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return fileResource{}, nil, err
	}
	if mediaType != "multipart/related" {
		return fileResource{}, nil, fmt.Errorf("content type %q, want multipart/related", mediaType)
	}

	reader := multipart.NewReader(r.Body, params["boundary"])

	metaPart, err := reader.NextPart()
	if err != nil {
		return fileResource{}, nil, err
	}
	var metadata fileResource
	if err := json.NewDecoder(metaPart).Decode(&metadata); err != nil {
		return fileResource{}, nil, err
	}

	dataPart, err := reader.NextPart()
	if err != nil {
		return fileResource{}, nil, err
	}
	data, err := io.ReadAll(dataPart)
	if err != nil {
		return fileResource{}, nil, err
	}
	return metadata, data, nil
}

// ---------------------------------------------------------------------------
// Test doubles for the collaborators
// ---------------------------------------------------------------------------

type fakeTokens struct {
	configured bool
	authorized bool
	err        error
}

func (f fakeTokens) Configured() bool { return f.configured }
func (f fakeTokens) Authorized() bool { return f.authorized }
func (f fakeTokens) Token(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return "test-token", nil
}

// memoryCache stands in for the store.
type memoryCache struct {
	mu      sync.Mutex
	folders map[string]string
}

func newMemoryCache() *memoryCache { return &memoryCache{folders: map[string]string{}} }

func (m *memoryCache) FolderID(path string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id, ok := m.folders[path]
	return id, ok
}

func (m *memoryCache) RememberFolder(path, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.folders[path] = id
	return nil
}

func (m *memoryCache) ForgetFolders() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.folders = map[string]string{}
	return nil
}

// archiveOne archives a receipt made of a single file, named after it.
func archiveOne(service *Service, period string, attachment bot.Attachment) (bot.ArchiveResult, error) {
	results, err := service.Archive(context.Background(), bot.ArchiveSet{
		Period:      period,
		BaseName:    strings.TrimSuffix(attachment.FileName, filepath.Ext(attachment.FileName)),
		Attachments: []bot.Attachment{attachment},
	})
	if err != nil {
		return bot.ArchiveResult{}, err
	}
	return results[0], nil
}

func newService(fake *fakeDrive, root string, cache FolderCache) *Service {
	return New(Options{
		Tokens:     fakeTokens{configured: true, authorized: true},
		RootFolder: root,
		Cache:      cache,
		Logger:     slog.New(slog.DiscardHandler),
		APIBase:    fake.server.URL + "/drive/v3",
		UploadBase: fake.server.URL + "/upload/drive/v3",
	})
}

func receipt() bot.Attachment {
	return bot.Attachment{
		Kind:     bot.KindImage,
		FileName: "2026-09 - Rent.jpg",
		MIMEType: "image/jpeg",
		Data:     []byte("the scanned receipt"),
	}
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestArchiveBuildsTheNestedFolderPath(t *testing.T) {
	fake := newFakeDrive(t)
	service := newService(fake, "Documents/Rent", newMemoryCache())

	result, err := archiveOne(service, "2026-09", receipt())
	if err != nil {
		t.Fatalf("Archive: %v", err)
	}

	documents := fake.byName(t, "Documents")
	if documents.parent != rootAlias {
		t.Errorf("Documents sits in %q, want the drive root", documents.parent)
	}
	rent := fake.byName(t, "Rent")
	if rent.parent != documents.id {
		t.Errorf("Rent sits in %q, want inside Documents (%s)", rent.parent, documents.id)
	}
	year := fake.byName(t, "2026")
	if year.parent != rent.id {
		t.Errorf("2026 sits in %q, want inside Rent (%s)", year.parent, rent.id)
	}
	for _, folder := range []*fakeFile{documents, rent, year} {
		if folder.mimeType != folderMIME {
			t.Errorf("%q was created as %q, want a folder", folder.name, folder.mimeType)
		}
	}

	file := fake.byName(t, "2026-09 - Rent.jpg")
	if file.parent != year.id {
		t.Errorf("the receipt sits in %q, want inside the year folder (%s)", file.parent, year.id)
	}
	if string(file.data) != "the scanned receipt" {
		t.Errorf("uploaded bytes = %q, want the receipt itself", file.data)
	}
	if file.mimeType != "image/jpeg" {
		t.Errorf("uploaded MIME type = %q, want image/jpeg", file.mimeType)
	}
	if result.FileID != file.id || result.URL == "" {
		t.Errorf("result = %+v, want the ID and link of the uploaded file (%s)", result, file.id)
	}
}

func TestRememberedFoldersSurviveARestart(t *testing.T) {
	fake := newFakeDrive(t)
	cache := newMemoryCache()

	if _, err := archiveOne(newService(fake, "Rent Receipts", cache), "2026-09", receipt()); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	folderCount := len(fake.files)

	// A restart keeps only what the cache holds.
	fake.reset()
	restarted := newService(fake, "Rent Receipts", cache)
	if _, err := archiveOne(restarted, "2026-10", bot.Attachment{
		FileName: "2026-10 - Rent.jpg", MIMEType: "image/jpeg", Data: []byte("october"),
	}); err != nil {
		t.Fatalf("Archive after restart: %v", err)
	}

	if got := len(fake.files); got != folderCount+1 {
		t.Errorf("the fake drive holds %d files, want %d: the folders were created again", got, folderCount+1)
	}
	if count := fake.callsMatching("POST /drive/v3/files"); count != 0 {
		t.Errorf("%d folders were created on the second run, want none", count)
	}
}

func TestAFolderMovedInDriveIsStillUsed(t *testing.T) {
	fake := newFakeDrive(t)
	cache := newMemoryCache()

	if _, err := archiveOne(newService(fake, "Rent Receipts", cache), "2026-09", receipt()); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	// The user drags the folder somewhere else in the Drive web UI. Its ID
	// does not change, so the add-on has to keep writing into it.
	root := fake.byName(t, "Rent Receipts")
	elsewhere := fake.add(&fakeFile{name: "Somewhere else", mimeType: folderMIME, parent: rootAlias})
	root.parent = elsewhere.id

	fake.reset()
	restarted := newService(fake, "Rent Receipts", cache)
	if _, err := archiveOne(restarted, "2026-10", bot.Attachment{
		FileName: "2026-10 - Rent.jpg", MIMEType: "image/jpeg", Data: []byte("october"),
	}); err != nil {
		t.Fatalf("Archive after the move: %v", err)
	}

	if count := fake.callsMatching("POST /drive/v3/files"); count != 0 {
		t.Errorf("%d folders were created after the move, want none", count)
	}
	if got := fake.byName(t, "2026-10 - Rent.jpg").parent; got != fake.byName(t, "2026").id {
		t.Errorf("the receipt landed in %q, want the original year folder", got)
	}
}

func TestADeletedFolderIsCreatedAgain(t *testing.T) {
	fake := newFakeDrive(t)
	cache := newMemoryCache()

	if _, err := archiveOne(newService(fake, "Rent Receipts", cache), "2026-09", receipt()); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	// The user throws the whole tree away.
	for _, file := range fake.files {
		file.trashed = true
	}

	restarted := newService(fake, "Rent Receipts", cache)
	if _, err := archiveOne(restarted, "2026-10", bot.Attachment{
		FileName: "2026-10 - Rent.jpg", MIMEType: "image/jpeg", Data: []byte("october"),
	}); err != nil {
		t.Fatalf("Archive after the deletion: %v", err)
	}

	live := 0
	for _, file := range fake.files {
		if !file.trashed && file.mimeType == folderMIME {
			live++
		}
	}
	if live != 2 {
		t.Errorf("%d live folders, want the root and the year created again", live)
	}
}

func TestAnUnreachableDriveDoesNotDuplicateFolders(t *testing.T) {
	fake := newFakeDrive(t)
	cache := newMemoryCache()

	if _, err := archiveOne(newService(fake, "Rent Receipts", cache), "2026-09", receipt()); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	before := len(fake.files)

	// Checking the remembered folder fails for a reason that says nothing
	// about whether the folder is still there.
	root := fake.byName(t, "Rent Receipts")
	fake.failStatus["GET /drive/v3/files/"+root.id] = http.StatusInternalServerError

	restarted := newService(fake, "Rent Receipts", cache)
	_, err := archiveOne(restarted, "2026-10", receipt())
	if err == nil {
		t.Fatal("Archive succeeded while Drive was failing, want the error surfaced")
	}
	if len(fake.files) != before {
		t.Errorf("the fake drive holds %d files, want %d: a transient failure created a duplicate folder", len(fake.files), before)
	}
}

func TestArchivingAPeriodTwiceReplacesTheFile(t *testing.T) {
	fake := newFakeDrive(t)
	service := newService(fake, "Rent Receipts", newMemoryCache())

	first, err := archiveOne(service, "2026-09", receipt())
	if err != nil {
		t.Fatalf("Archive: %v", err)
	}

	replacement := receipt()
	replacement.Data = []byte("the corrected receipt")

	second, err := archiveOne(service, "2026-09", replacement)
	if err != nil {
		t.Fatalf("second Archive: %v", err)
	}

	if second.FileID != first.FileID {
		t.Errorf("the second upload created %s instead of replacing %s", second.FileID, first.FileID)
	}
	if got := string(fake.files[first.FileID].data); got != "the corrected receipt" {
		t.Errorf("stored bytes = %q, want the replacement", got)
	}
}

func TestAReceiptResentInAnotherFormatSupersedesTheOldOne(t *testing.T) {
	fake := newFakeDrive(t)
	service := newService(fake, "Rent Receipts", newMemoryCache())

	if _, err := archiveOne(service, "2026-09", receipt()); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	asPDF := bot.Attachment{
		Kind: bot.KindPDF, FileName: "2026-09 - Rent.pdf",
		MIMEType: "application/pdf", Data: []byte("%PDF-1.4"),
	}
	if _, err := archiveOne(service, "2026-09", asPDF); err != nil {
		t.Fatalf("Archive as PDF: %v", err)
	}

	if jpg := fake.byName(t, "2026-09 - Rent.jpg"); !jpg.trashed {
		t.Error("the superseded JPEG is still in the folder, so the period has two receipts")
	}
	if pdf := fake.byName(t, "2026-09 - Rent.pdf"); pdf.trashed {
		t.Error("the receipt just uploaded was trashed")
	}
}

func TestARejectedTokenAsksForANewAuthorization(t *testing.T) {
	fake := newFakeDrive(t)
	service := New(Options{
		Tokens:     fakeTokens{configured: true, authorized: true},
		RootFolder: "Rent Receipts",
		Logger:     slog.New(slog.DiscardHandler),
		APIBase:    fake.server.URL + "/drive/v3",
		UploadBase: fake.server.URL + "/upload/drive/v3",
		HTTPClient: &http.Client{Transport: staleTokenTransport{}},
	})

	_, err := archiveOne(service, "2026-09", receipt())
	if !errors.Is(err, google.ErrNeedsReauth) {
		t.Fatalf("error = %v, want ErrNeedsReauth so the panel can ask for a new authorization", err)
	}
}

// staleTokenTransport answers every request the way Drive answers a revoked
// token.
type staleTokenTransport struct{}

func (staleTokenTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusUnauthorized,
		Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"Invalid Credentials"}}`)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}, nil
}

func TestAnUnauthorizedServiceExplainsItself(t *testing.T) {
	fake := newFakeDrive(t)

	unconfigured := New(Options{Tokens: fakeTokens{}, APIBase: fake.server.URL})
	if unconfigured.Available() {
		t.Error("a service without credentials reports itself available")
	}
	english := lang.For(lang.Default)
	if got := english.Render(unconfigured.Reason()); !strings.Contains(got, "google_client_id") {
		t.Errorf("reason = %q, want it to name the missing options", got)
	}

	unauthorized := New(Options{Tokens: fakeTokens{configured: true}, APIBase: fake.server.URL})
	if unauthorized.Available() {
		t.Error("an unauthorized service reports itself available")
	}
	if got := english.Render(unauthorized.Reason()); !strings.Contains(got, "panel") {
		t.Errorf("reason = %q, want it to point at the panel", got)
	}
	if _, err := archiveOne(unauthorized, "2026-09", receipt()); err == nil {
		t.Error("an unauthorized service archived a receipt")
	}
}

func TestQuoteEscapesTheDriveQueryLanguage(t *testing.T) {
	cases := map[string]string{
		"Rent Receipts": `'Rent Receipts'`,
		"Bob's folder":  `'Bob\'s folder'`,
		`back\slash`:    `'back\\slash'`,
	}
	for input, want := range cases {
		if got := quote(input); got != want {
			t.Errorf("quote(%q) = %s, want %s", input, got, want)
		}
	}
}

func TestAnAlbumKeepsEveryPageAndSupersedesTheRest(t *testing.T) {
	fake := newFakeDrive(t)
	service := newService(fake, "Rent Receipts", newMemoryCache())
	ctx := context.Background()

	page := func(name, data string) bot.Attachment {
		return bot.Attachment{Kind: bot.KindImage, FileName: name, MIMEType: "image/jpeg", Data: []byte(data)}
	}
	archive := func(pages ...bot.Attachment) []bot.ArchiveResult {
		t.Helper()
		results, err := service.Archive(ctx, bot.ArchiveSet{Period: "2026-09", BaseName: "2026-09 - Rent", Attachments: pages})
		if err != nil {
			t.Fatalf("Archive: %v", err)
		}
		if len(results) != len(pages) {
			t.Fatalf("%d results for %d pages", len(results), len(pages))
		}
		return results
	}

	// First a single photo, then the same period as a three page album.
	if _, err := archiveOne(service, "2026-09", receipt()); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	three := archive(
		page("2026-09 - Rent (1).jpg", "one"),
		page("2026-09 - Rent (2).jpg", "two"),
		page("2026-09 - Rent (3).jpg", "three"),
	)
	if three[0].FileID == three[1].FileID || three[1].FileID == three[2].FileID {
		t.Fatalf("pages share a drive file: %+v", three)
	}
	if !fake.byName(t, "2026-09 - Rent.jpg").trashed {
		t.Error("the single photo the album replaced is still in the folder")
	}
	for _, name := range []string{"2026-09 - Rent (1).jpg", "2026-09 - Rent (2).jpg", "2026-09 - Rent (3).jpg"} {
		if fake.byName(t, name).trashed {
			t.Errorf("%s was trashed by its own album", name)
		}
	}

	// Sent again with two pages: those are replaced in place, the third goes.
	two := archive(page("2026-09 - Rent (1).jpg", "uno"), page("2026-09 - Rent (2).jpg", "dos"))
	if two[0].FileID != three[0].FileID || two[1].FileID != three[1].FileID {
		t.Errorf("the pages were uploaded again instead of replaced: %+v then %+v", three, two)
	}
	if got := string(fake.files[two[1].FileID].data); got != "dos" {
		t.Errorf("page 2 holds %q, want the new bytes", got)
	}
	if !fake.byName(t, "2026-09 - Rent (3).jpg").trashed {
		t.Error("the page the new album no longer has is still in the folder")
	}
}
