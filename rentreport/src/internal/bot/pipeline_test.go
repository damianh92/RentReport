package bot

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"rentreport/internal/store"
	"rentreport/internal/telegram"

	"rentreport/internal/lang"
)

// ---------------------------------------------------------------------------
// Pipeline stage doubles
// ---------------------------------------------------------------------------

type fakeArchiver struct {
	mu        sync.Mutex
	available bool
	reason    string
	err       error
	fetchErr  error
	archived  []Attachment
	sets      []ArchiveSet
	files     map[string][]byte
}

func newFakeArchiver() *fakeArchiver {
	return &fakeArchiver{available: true, files: map[string][]byte{}}
}

func (f *fakeArchiver) Available() bool { return f.available }

func (f *fakeArchiver) Reason() lang.Ref {
	if f.reason != "" {
		return lang.Msg(f.reason)
	}
	return lang.Msg("stage.drive.not_authorized")
}

func (f *fakeArchiver) Archive(_ context.Context, set ArchiveSet) ([]ArchiveResult, error) {
	if f.err != nil {
		return nil, f.err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.sets = append(f.sets, set)
	results := make([]ArchiveResult, 0, len(set.Attachments))
	for _, attachment := range set.Attachments {
		id := "drive-" + attachment.FileName
		f.archived = append(f.archived, attachment)
		f.files[id] = attachment.Data
		results = append(results, ArchiveResult{FileID: id, URL: "https://drive.example/" + id})
	}
	return results, nil
}

func (f *fakeArchiver) Fetch(_ context.Context, fileID string) ([]byte, error) {
	if f.fetchErr != nil {
		return nil, f.fetchErr
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	data, ok := f.files[fileID]
	if !ok {
		return nil, errors.New("no such file")
	}
	return data, nil
}

func (f *fakeArchiver) archiveCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.archived)
}

type sentMessage struct {
	Recipient  string
	Caption    string
	Attachment Attachment
}

type fakeMessenger struct {
	mu        sync.Mutex
	available bool
	reason    string
	err       error
	linkErr   error
	sent      []sentMessage
	linkCalls int
}

func newFakeMessenger() *fakeMessenger { return &fakeMessenger{available: true} }

func (f *fakeMessenger) Available() bool { return f.available }

func (f *fakeMessenger) Reason() lang.Ref {
	if f.reason != "" {
		return lang.Msg(f.reason)
	}
	return lang.Msg("stage.whatsapp.not_linked")
}

func (f *fakeMessenger) Send(_ context.Context, recipient, caption string, attachment Attachment) error {
	if f.err != nil {
		return f.err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.sent = append(f.sent, sentMessage{Recipient: recipient, Caption: caption, Attachment: attachment})
	return nil
}

func (f *fakeMessenger) Link() error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.linkCalls++
	return f.linkErr
}

func (f *fakeMessenger) delivered() []sentMessage {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]sentMessage, len(f.sent))
	copy(out, f.sent)
	return out
}

// commandUpdate builds a text message carrying a command.
func commandUpdate(updateID int64, command string) telegram.Update {
	return telegram.Update{
		UpdateID: updateID,
		Message: &telegram.Message{
			MessageID: 200 + updateID,
			From:      &telegram.User{ID: 7, FirstName: "Damian"},
			Chat:      telegram.Chat{ID: testChatID, Type: "supergroup"},
			Text:      command,
		},
	}
}

// confirmReceipt walks a photo through to the confirm button.
func confirmReceipt(t *testing.T, b *Bot, st *store.Store) {
	t.Helper()

	ctx := context.Background()
	b.handleUpdate(ctx, photoUpdate(1))

	pending, found := st.LatestPending(testChatID)
	if !found {
		t.Fatal("the receipt did not produce a confirmation")
	}
	b.handleUpdate(ctx, callbackUpdate(2, "ok:"+pending.ID))
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestConfirmingRunsTheWholePipeline(t *testing.T) {
	fake := newFakeTelegram([]byte("the scanned receipt"))
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	archiver, messenger := newFakeArchiver(), newFakeMessenger()
	b, st := newTestBotWith(t, fake, now, archiver, messenger)

	confirmReceipt(t, b, st)

	if archiver.archiveCount() != 1 {
		t.Fatalf("%d receipts archived, want 1", archiver.archiveCount())
	}

	delivered := messenger.delivered()
	if len(delivered) != 1 {
		t.Fatalf("%d receipts sent, want 1", len(delivered))
	}
	if delivered[0].Recipient != "+5491122334455" {
		t.Errorf("recipient = %q, want the configured number", delivered[0].Recipient)
	}
	if delivered[0].Caption != "Comprobante de septiembre 2026" {
		t.Errorf("caption = %q, want the rendered template", delivered[0].Caption)
	}
	if string(delivered[0].Attachment.Data) != "the scanned receipt" {
		t.Errorf("sent bytes = %q, want the downloaded receipt", delivered[0].Attachment.Data)
	}

	receipt, found := st.ReceiptFor("2026-09")
	if !found {
		t.Fatal("the receipt was not recorded")
	}
	if receipt.Status != store.StatusDelivered {
		t.Errorf("status = %q, want delivered", receipt.Status)
	}
	if receipt.DeliveredAt == nil {
		t.Error("the delivery time was not recorded")
	}
	if receipt.DriveURL == "" {
		t.Error("the drive link was not recorded, so the panel cannot link to it")
	}
}

func TestAFailedDeliveryKeepsTheArchivedReceipt(t *testing.T) {
	fake := newFakeTelegram([]byte("the scanned receipt"))
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	archiver, messenger := newFakeArchiver(), newFakeMessenger()
	messenger.err = errors.New("the phone is offline")

	b, st := newTestBotWith(t, fake, now, archiver, messenger)
	confirmReceipt(t, b, st)

	receipt, found := st.ReceiptFor("2026-09")
	if !found {
		t.Fatal("the receipt was not recorded")
	}
	if receipt.Status != store.StatusArchived {
		t.Errorf("status = %q, want archived: the upload did succeed", receipt.Status)
	}
	if receipt.Error == "" {
		t.Error("the delivery error was not recorded")
	}

	last := text(t, fake.lastCall(t, "editMessageText"))
	if !strings.Contains(last, "/"+b.t.T("cmd.resend.name")) {
		t.Errorf("the failure message does not say how to retry: %q", last)
	}
}

func TestResendReadsTheReceiptBackInsteadOfUploadingItAgain(t *testing.T) {
	fake := newFakeTelegram([]byte("the scanned receipt"))
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	archiver, messenger := newFakeArchiver(), newFakeMessenger()
	messenger.err = errors.New("the phone is offline")

	b, st := newTestBotWith(t, fake, now, archiver, messenger)
	confirmReceipt(t, b, st)

	downloadsBefore := fake.downloadCount()
	messenger.err = nil

	b.handleUpdate(context.Background(), commandUpdate(3, "/resend"))

	delivered := messenger.delivered()
	if len(delivered) != 1 {
		t.Fatalf("%d receipts sent, want the one resend", len(delivered))
	}
	if string(delivered[0].Attachment.Data) != "the scanned receipt" {
		t.Errorf("resent bytes = %q, want what Drive holds", delivered[0].Attachment.Data)
	}

	if archiver.archiveCount() != 1 {
		t.Errorf("%d uploads, want the receipt archived only once", archiver.archiveCount())
	}
	if fake.downloadCount() != downloadsBefore {
		t.Error("the resend went back to Telegram for the file instead of reading it from Drive")
	}

	receipt, _ := st.ReceiptFor("2026-09")
	if receipt.Status != store.StatusDelivered {
		t.Errorf("status = %q, want delivered after the resend", receipt.Status)
	}
	if receipt.Error != "" {
		t.Errorf("the earlier failure is still recorded: %q", receipt.Error)
	}
}

func TestResendTakesAPeriod(t *testing.T) {
	fake := newFakeTelegram([]byte("the scanned receipt"))
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	archiver, messenger := newFakeArchiver(), newFakeMessenger()
	b, st := newTestBotWith(t, fake, now, archiver, messenger)
	confirmReceipt(t, b, st)

	ctx := context.Background()
	b.handleUpdate(ctx, commandUpdate(3, "/resend 2026-09"))
	if got := len(messenger.delivered()); got != 2 {
		t.Fatalf("%d deliveries, want the original plus the resend", got)
	}

	b.handleUpdate(ctx, commandUpdate(4, "/resend 2020-01"))
	if got := len(messenger.delivered()); got != 2 {
		t.Errorf("%d deliveries, want no delivery for a period with no receipt", got)
	}
	if reply := text(t, fake.lastCall(t, "sendMessage")); !strings.Contains(reply, "2020-01") {
		t.Errorf("reply = %q, want it to name the period that has nothing", reply)
	}

	_ = st
}

func TestAnUnavailableStageExplainsItself(t *testing.T) {
	fake := newFakeTelegram([]byte("the scanned receipt"))
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	archiver, messenger := newFakeArchiver(), newFakeMessenger()
	archiver.available = false
	archiver.reason = "stage.drive.not_authorized"

	b, st := newTestBotWith(t, fake, now, archiver, messenger)
	confirmReceipt(t, b, st)

	last := text(t, fake.lastCall(t, "editMessageText"))
	if !strings.Contains(last, b.t.T("stage.drive.not_authorized")) {
		t.Errorf("message = %q, want it to carry the reason the stage gave", last)
	}
	if len(messenger.delivered()) != 0 {
		t.Error("the receipt was forwarded even though it was never archived")
	}

	b.handleUpdate(context.Background(), commandUpdate(3, "/status"))
	status := text(t, fake.lastCall(t, "sendMessage"))
	if !strings.Contains(status, b.t.T("stage.drive.not_authorized")) {
		t.Errorf("/status = %q, want it to name what is missing", status)
	}
}

func TestLinkStartsThePairing(t *testing.T) {
	fake := newFakeTelegram(nil)
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	messenger := newFakeMessenger()
	messenger.available = false

	b, _ := newTestBotWith(t, fake, now, newFakeArchiver(), messenger)
	b.handleUpdate(context.Background(), commandUpdate(1, "/link"))

	if messenger.linkCalls != 1 {
		t.Fatalf("Link called %d times, want 1", messenger.linkCalls)
	}
	if reply := text(t, fake.lastCall(t, "sendMessage")); !strings.Contains(reply, "panel") {
		t.Errorf("reply = %q, want it to point at the panel where the QR code is", reply)
	}
}

func TestNotifyReachesTheConfiguredChat(t *testing.T) {
	fake := newFakeTelegram(nil)
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	b, _ := newTestBotWith(t, fake, now, newFakeArchiver(), newFakeMessenger())
	b.Notify(context.Background(), "WhatsApp is no longer linked")

	call := fake.lastCall(t, "sendMessage")
	if got := text(t, call); got != "WhatsApp is no longer linked" {
		t.Errorf("text = %q, want the notification", got)
	}
	if got, ok := call["chat_id"].(float64); !ok || int64(got) != testChatID {
		t.Errorf("chat_id = %v, want the configured chat", call["chat_id"])
	}
}
