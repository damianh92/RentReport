package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"rentreport/internal/config"
	"rentreport/internal/store"
	"rentreport/internal/telegram"

	"rentreport/internal/lang"
)

const testChatID int64 = -1001234567890

// fakeTelegram is a stand-in for the Bot API that records every call.
type fakeTelegram struct {
	mu        sync.Mutex
	calls     map[string][]map[string]any
	messages  int64
	fileData  []byte
	downloads int
	// files serves distinct bytes per file ID; anything else gets fileData.
	files map[string][]byte
	// batches are handed out by getUpdates in order, one per call.
	batches [][]telegram.Update
}

func newFakeTelegram(fileData []byte) *fakeTelegram {
	return &fakeTelegram{calls: map[string][]map[string]any{}, fileData: fileData}
}

func (f *fakeTelegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/")

	if strings.HasPrefix(path, "file/") {
		f.mu.Lock()
		f.downloads++
		data, ok := f.files[filepath.Base(path)]
		f.mu.Unlock()
		if !ok {
			data = f.fileData
		}
		w.Write(data)
		return
	}

	_, method, _ := strings.Cut(path, "/")

	payload := map[string]any{}
	_ = json.NewDecoder(r.Body).Decode(&payload)

	f.mu.Lock()
	f.calls[method] = append(f.calls[method], payload)
	f.messages++
	messageID := f.messages
	var batch []telegram.Update
	if method == "getUpdates" && len(f.batches) > 0 {
		batch, f.batches = f.batches[0], f.batches[1:]
	}
	f.mu.Unlock()

	var result any = true
	switch method {
	case "getMe":
		result = telegram.User{ID: 42, IsBot: true, Username: "rentbot"}
	case "sendMessage":
		result = telegram.Message{MessageID: messageID, Chat: telegram.Chat{ID: testChatID, Type: "supergroup"}}
	case "getFile":
		fileID, _ := payload["file_id"].(string)
		result = telegram.File{FileID: fileID, FilePath: "documents/" + fileID, FileSize: int64(len(f.fileData))}
	case "getUpdates":
		if batch == nil {
			batch = []telegram.Update{}
		}
		result = batch
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (f *fakeTelegram) callsTo(method string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]map[string]any, len(f.calls[method]))
	copy(out, f.calls[method])
	return out
}

func (f *fakeTelegram) lastCall(t *testing.T, method string) map[string]any {
	t.Helper()

	calls := f.callsTo(method)
	if len(calls) == 0 {
		t.Fatalf("expected at least one call to %s", method)
	}
	return calls[len(calls)-1]
}

func (f *fakeTelegram) downloadCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.downloads
}

// newTestBot wires a Bot against the fake API with a pinned clock and the
// placeholder pipeline stages.
func newTestBot(t *testing.T, fake *fakeTelegram, now time.Time) (*Bot, *store.Store) {
	t.Helper()

	return newTestBotWith(t, fake, now, nil, nil)
}

// newTestBotWith is newTestBot with the pipeline stages spelled out.
func newTestBotWith(t *testing.T, fake *fakeTelegram, now time.Time, archiver Archiver, messenger Messenger) (*Bot, *store.Store) {
	t.Helper()

	dir := t.TempDir()
	optionsPath := filepath.Join(dir, "options.json")
	options := `{
		"telegram_token": "test-token",
		"telegram_chat_id": ` + strconv.FormatInt(testChatID, 10) + `,
		"drive_folder_name": "Rent Receipts",
		"filename_template": "{YYYY}-{MM} - Rent",
		"whatsapp_recipient": "+5491122334455",
		"whatsapp_caption": "Comprobante de {MONTH} {YYYY}",
		"rollover_day": 28,
		"timezone": "America/Argentina/Buenos_Aires",
		"locale": "es",
		"log_level": "error"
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

	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	b := New(Options{
		Client:    telegram.New("test-token", telegram.WithAPIBase(server.URL)),
		Config:    cfg,
		Store:     st,
		Archiver:  archiver,
		Messenger: messenger,
		Now:       func() time.Time { return now },
	})
	return b, st
}

func photoUpdate(updateID int64) telegram.Update {
	return telegram.Update{
		UpdateID: updateID,
		Message: &telegram.Message{
			MessageID: 100,
			From:      &telegram.User{ID: 7, FirstName: "Damian"},
			Chat:      telegram.Chat{ID: testChatID, Type: "supergroup"},
			Photo: []telegram.PhotoSize{
				{FileID: "small", FileSize: 1000, Width: 90, Height: 120},
				{FileID: "large", FileSize: 250000, Width: 900, Height: 1200},
			},
		},
	}
}

func callbackUpdate(updateID int64, data string) telegram.Update {
	return telegram.Update{
		UpdateID: updateID,
		CallbackQuery: &telegram.CallbackQuery{
			ID:   "cb-1",
			From: &telegram.User{ID: 7, FirstName: "Damian"},
			Data: data,
			Message: &telegram.Message{
				MessageID: 1,
				Chat:      telegram.Chat{ID: testChatID, Type: "supergroup"},
			},
		},
	}
}

func text(t *testing.T, call map[string]any) string {
	t.Helper()

	value, ok := call["text"].(string)
	if !ok {
		t.Fatalf("call has no text field: %v", call)
	}
	return value
}

// TestReceiptFlow walks a photo through confirmation, a period change and the
// confirm button, which is the whole Telegram milestone end to end.
func TestReceiptFlow(t *testing.T) {
	ctx := context.Background()
	// 5 September is before the rollover day, so the receipt covers September.
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	fake := newFakeTelegram([]byte("pretend this is a scanned receipt"))
	b, st := newTestBot(t, fake, now)

	// A photo arrives and the bot asks for confirmation.
	b.handleUpdate(ctx, photoUpdate(1))

	prompt := fake.lastCall(t, "sendMessage")
	promptText := text(t, prompt)
	for _, want := range []string{"septiembre 2026", "2026-09 - Rent.jpg", "Rent Receipts/2026", "+5491122334455", "Damian"} {
		if !strings.Contains(promptText, want) {
			t.Errorf("confirmation prompt is missing %q:\n%s", want, promptText)
		}
	}
	if prompt["reply_markup"] == nil {
		t.Error("confirmation prompt has no inline keyboard")
	}
	if prompt["reply_to_message_id"] != float64(100) {
		t.Errorf("prompt should reply to the receipt, got %v", prompt["reply_to_message_id"])
	}

	pending, found := st.LatestPending(testChatID)
	if !found {
		t.Fatal("the receipt was not stored as pending")
	}
	if pending.Period != "2026-09" {
		t.Errorf("pending period = %s, want 2026-09", pending.Period)
	}
	// The largest rendition of the photo must be the one archived.
	if pending.Files[0].FileID != "large" {
		t.Errorf("pending file ID = %s, want the largest photo", pending.Files[0].FileID)
	}

	// The user moves the period one month forward.
	b.handleUpdate(ctx, callbackUpdate(2, "sh:"+pending.ID+":1"))

	shifted, found := st.LatestPending(testChatID)
	if !found {
		t.Fatal("the pending receipt disappeared after shifting the period")
	}
	if shifted.Period != "2026-10" {
		t.Errorf("shifted period = %s, want 2026-10", shifted.Period)
	}
	if shifted.Files[0].FileName != "2026-10 - Rent.jpg" {
		t.Errorf("shifted file name = %s, want 2026-10 - Rent.jpg", shifted.Files[0].FileName)
	}

	edited := text(t, fake.lastCall(t, "editMessageText"))
	if !strings.Contains(edited, "octubre 2026") {
		t.Errorf("refreshed prompt does not show the new period:\n%s", edited)
	}

	// The user confirms.
	b.handleUpdate(ctx, callbackUpdate(3, "ok:"+shifted.ID))

	if fake.downloadCount() != 1 {
		t.Errorf("expected exactly one file download, got %d", fake.downloadCount())
	}
	if _, stillPending := st.Pending(shifted.ID); stillPending {
		t.Error("the confirmation should be cleared once it is acted on")
	}

	final := text(t, fake.lastCall(t, "editMessageText"))
	if !strings.Contains(final, "2026-10 - Rent.jpg") || !strings.Contains(final, b.t.T("stage.drive.unwired")) {
		t.Errorf("final message should report the download and the missing Drive stage:\n%s", final)
	}
	if len(fake.callsTo("answerCallbackQuery")) != 2 {
		t.Errorf("every button press must be acknowledged, got %d", len(fake.callsTo("answerCallbackQuery")))
	}
}

// TestConfirmIsIdempotent guards against a double tap running the pipeline
// twice, which would upload and send the receipt to the landlord twice.
func TestConfirmIsIdempotent(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	fake := newFakeTelegram([]byte("receipt"))
	b, st := newTestBot(t, fake, now)

	b.handleUpdate(ctx, photoUpdate(1))
	pending, _ := st.LatestPending(testChatID)

	b.handleUpdate(ctx, callbackUpdate(2, "ok:"+pending.ID))
	b.handleUpdate(ctx, callbackUpdate(3, "ok:"+pending.ID))

	if fake.downloadCount() != 1 {
		t.Errorf("the pipeline ran %d times, want exactly 1", fake.downloadCount())
	}
}

func TestCancelLeavesNothingBehind(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	fake := newFakeTelegram([]byte("receipt"))
	b, st := newTestBot(t, fake, now)

	b.handleUpdate(ctx, photoUpdate(1))
	pending, _ := st.LatestPending(testChatID)

	b.handleUpdate(ctx, callbackUpdate(2, "no:"+pending.ID))

	if st.PendingCount() != 0 {
		t.Error("cancelling should clear the pending confirmation")
	}
	if fake.downloadCount() != 0 {
		t.Error("cancelling must not download anything")
	}
	if final := text(t, fake.lastCall(t, "editMessageText")); final != b.t.T("bot.cancelled.long") {
		t.Errorf("cancel message = %q", final)
	}
}

// TestUnauthorizedChatIgnored is the guard that keeps a stranger who finds the
// bot from pushing receipts into the landlord's WhatsApp.
func TestUnauthorizedChatIgnored(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	fake := newFakeTelegram([]byte("receipt"))
	b, st := newTestBot(t, fake, now)

	intruder := photoUpdate(1)
	intruder.Message.Chat.ID = 999

	b.handleUpdate(ctx, intruder)

	if st.PendingCount() != 0 {
		t.Error("a receipt from an unauthorized chat must be ignored")
	}
	if calls := fake.callsTo("sendMessage"); len(calls) != 0 {
		t.Errorf("the bot must not answer an unauthorized chat, sent %d messages", len(calls))
	}
}

func TestPeriodCommandOverridesPendingReceipt(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	fake := newFakeTelegram([]byte("receipt"))
	b, st := newTestBot(t, fake, now)

	b.handleUpdate(ctx, photoUpdate(1))

	command := telegram.Update{
		UpdateID: 2,
		Message: &telegram.Message{
			MessageID: 101,
			From:      &telegram.User{ID: 7, FirstName: "Damian"},
			Chat:      telegram.Chat{ID: testChatID, Type: "supergroup"},
			Text:      "/period@rentbot 2026-07",
		},
	}
	b.handleUpdate(ctx, command)

	pending, found := st.LatestPending(testChatID)
	if !found {
		t.Fatal("the pending receipt disappeared")
	}
	if pending.Period != "2026-07" {
		t.Errorf("period = %s, want 2026-07", pending.Period)
	}
	if pending.Files[0].FileName != "2026-07 - Rent.jpg" {
		t.Errorf("file name = %s, want 2026-07 - Rent.jpg", pending.Files[0].FileName)
	}
}

func TestUnsupportedFileIsRejected(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	fake := newFakeTelegram([]byte("receipt"))
	b, st := newTestBot(t, fake, now)

	update := telegram.Update{
		UpdateID: 1,
		Message: &telegram.Message{
			MessageID: 100,
			From:      &telegram.User{ID: 7, FirstName: "Damian"},
			Chat:      telegram.Chat{ID: testChatID, Type: "supergroup"},
			Document: &telegram.Document{
				FileID:   "doc-1",
				FileName: "notes.txt",
				MimeType: "text/plain",
				FileSize: 120,
			},
		},
	}
	b.handleUpdate(ctx, update)

	if st.PendingCount() != 0 {
		t.Error("an unsupported file must not create a pending confirmation")
	}
	if reply := text(t, fake.lastCall(t, "sendMessage")); !strings.Contains(reply, "text/plain") {
		t.Errorf("reply = %q", reply)
	}
}

func TestPDFIsAcceptedAsDocument(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	fake := newFakeTelegram([]byte("%PDF-1.7"))
	b, st := newTestBot(t, fake, now)

	update := telegram.Update{
		UpdateID: 1,
		Message: &telegram.Message{
			MessageID: 100,
			From:      &telegram.User{ID: 7, FirstName: "Damian"},
			Chat:      telegram.Chat{ID: testChatID, Type: "supergroup"},
			Document: &telegram.Document{
				FileID:   "doc-1",
				FileName: "comprobante.pdf",
				MimeType: "application/pdf",
				FileSize: 245000,
			},
		},
	}
	b.handleUpdate(ctx, update)

	pending, found := st.LatestPending(testChatID)
	if !found {
		t.Fatal("the PDF was not accepted")
	}
	if pending.Files[0].Kind != string(KindPDF) {
		t.Errorf("kind = %s, want %s", pending.Files[0].Kind, KindPDF)
	}
	if pending.Files[0].FileName != "2026-09 - Rent.pdf" {
		t.Errorf("file name = %s, want 2026-09 - Rent.pdf", pending.Files[0].FileName)
	}
}

// TestExpiredConfirmationIsHandled covers the button of a prompt whose pending
// entry was pruned, which happens after a restart plus a day of silence.
func TestExpiredConfirmationIsHandled(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	fake := newFakeTelegram([]byte("receipt"))
	b, _ := newTestBot(t, fake, now)

	b.handleUpdate(ctx, callbackUpdate(1, "ok:deadbeef"))

	if fake.downloadCount() != 0 {
		t.Error("an expired confirmation must not download anything")
	}
	if edited := text(t, fake.lastCall(t, "editMessageText")); edited != b.t.T("bot.expired.long") {
		t.Errorf("edited message = %q", edited)
	}
}

// testNow pins the clock for the command tests, which do not care about it.
var testNow = time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

// TestEitherLanguageCommandsTheBot is what makes the locale option safe to
// change: whatever it says, the words the user already has in their muscle
// memory keep working.
func TestEitherLanguageCommandsTheBot(t *testing.T) {
	for _, typed := range []string{"/status", "/estado", "/status@rentbot", "/ESTADO"} {
		t.Run(typed, func(t *testing.T) {
			fake := newFakeTelegram(nil)
			b, _ := newTestBot(t, fake, testNow)

			b.handleUpdate(context.Background(), commandUpdate(1, typed))

			reply := text(t, fake.lastCall(t, "sendMessage"))
			if !strings.Contains(reply, b.t.T("bot.status.setup")) {
				t.Errorf("%s did not answer with the status: %q", typed, reply)
			}
		})
	}
}

// TestAnUnknownCommandIsNotSilentlyIgnored guards the other side of the alias
// table: a word no language uses has to say so rather than do nothing.
func TestAnUnknownCommandIsNotSilentlyIgnored(t *testing.T) {
	fake := newFakeTelegram(nil)
	b, _ := newTestBot(t, fake, testNow)

	b.handleUpdate(context.Background(), commandUpdate(1, "/nonsense"))

	if reply := text(t, fake.lastCall(t, "sendMessage")); reply != b.t.T("bot.unknown_command") {
		t.Errorf("reply = %q, want the unknown command message", reply)
	}
}

// TestTheCommandMenuFollowsTheLocale checks what Telegram is told to show. The
// test bot is configured in Spanish, so the menu has to be too.
func TestTheCommandMenuFollowsTheLocale(t *testing.T) {
	fake := newFakeTelegram(nil)
	b, _ := newTestBot(t, fake, testNow)

	menu := commandMenu(b.t)
	if len(menu) != len(lang.CommandKeys()) {
		t.Fatalf("%d commands published, want %d", len(menu), len(lang.CommandKeys()))
	}
	if menu[0].Command != "estado" {
		t.Errorf("the menu starts with /%s, want the Spanish name", menu[0].Command)
	}
	for _, command := range menu {
		if command.Description == "" || strings.HasPrefix(command.Description, "!") {
			t.Errorf("/%s has no description: %q", command.Command, command.Description)
		}
	}
}
