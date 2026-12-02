package bot

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"rentreport/internal/store"
	"rentreport/internal/telegram"
)

// albumPhoto builds one photo of an album, as Telegram delivers it: a message
// of its own carrying the album's media group ID.
func albumPhoto(updateID, messageID int64, fileID string) telegram.Update {
	return telegram.Update{
		UpdateID: updateID,
		Message: &telegram.Message{
			MessageID:    messageID,
			From:         &telegram.User{ID: 7, FirstName: "Damian"},
			Chat:         telegram.Chat{ID: testChatID, Type: "supergroup"},
			MediaGroupID: "album-1",
			Photo:        []telegram.PhotoSize{{FileID: fileID, FileSize: 2048, Width: 900, Height: 1200}},
		},
	}
}

// albumFixture is a bot with two photos of distinct content on Telegram.
func albumFixture(t *testing.T) (*Bot, *store.Store, *fakeTelegram, *fakeArchiver, *fakeMessenger) {
	t.Helper()

	fake := newFakeTelegram([]byte("unused"))
	fake.files = map[string][]byte{"page-1": []byte("first page"), "page-2": []byte("second page")}
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)

	archiver, messenger := newFakeArchiver(), newFakeMessenger()
	b, st := newTestBotWith(t, fake, now, archiver, messenger)
	return b, st, fake, archiver, messenger
}

func TestAnAlbumBecomesOneReceiptWithEveryPhoto(t *testing.T) {
	ctx := context.Background()
	b, st, fake, archiver, messenger := albumFixture(t)

	// Telegram can deliver the photos in either order; the album keeps the
	// order they were sent in.
	b.handleUpdate(ctx, albumPhoto(1, 101, "page-2"))
	b.handleUpdate(ctx, albumPhoto(2, 100, "page-1"))

	b.settleAlbums(ctx)
	if got := len(fake.callsTo("sendMessage")); got != 0 {
		t.Fatalf("%d prompts sent while the album could still grow, want none", got)
	}
	b.settleAlbums(ctx)

	prompts := fake.callsTo("sendMessage")
	if len(prompts) != 1 {
		t.Fatalf("%d prompts, want one for the whole album", len(prompts))
	}
	prompt := text(t, prompts[0])
	for _, name := range []string{"2026-09 - Rent (1).jpg", "2026-09 - Rent (2).jpg"} {
		if !strings.Contains(prompt, name) {
			t.Errorf("the prompt does not list %s:\n%s", name, prompt)
		}
	}
	if reply, _ := prompts[0]["reply_to_message_id"].(float64); int64(reply) != 100 {
		t.Errorf("the prompt answers message %v, want the first photo", prompts[0]["reply_to_message_id"])
	}

	pending, found := st.LatestPending(testChatID)
	if !found {
		t.Fatal("the album did not produce a confirmation")
	}
	b.handleUpdate(ctx, callbackUpdate(3, "ok:"+pending.ID))

	if len(archiver.sets) != 1 {
		t.Fatalf("%d archive calls, want the album archived as one receipt", len(archiver.sets))
	}
	set := archiver.sets[0]
	if set.BaseName != "2026-09 - Rent" || len(set.Attachments) != 2 {
		t.Fatalf("archived %q with %d files, want the base name and both photos", set.BaseName, len(set.Attachments))
	}
	if string(set.Attachments[0].Data) != "first page" || string(set.Attachments[1].Data) != "second page" {
		t.Errorf("archived %q then %q, want the photos in order", set.Attachments[0].Data, set.Attachments[1].Data)
	}

	delivered := messenger.delivered()
	if len(delivered) != 2 {
		t.Fatalf("%d photos sent over WhatsApp, want both", len(delivered))
	}
	if delivered[0].Caption != "Comprobante de septiembre 2026" || delivered[1].Caption != "" {
		t.Errorf("captions = %q, %q; want it on the first photo only", delivered[0].Caption, delivered[1].Caption)
	}
	if string(delivered[1].Attachment.Data) != "second page" {
		t.Errorf("second photo sent = %q", delivered[1].Attachment.Data)
	}

	receipt, found := st.ReceiptFor("2026-09")
	if !found {
		t.Fatal("the receipt was not recorded")
	}
	if receipt.Status != store.StatusDelivered || len(receipt.Files) != 2 {
		t.Fatalf("receipt = %+v, want delivered with both files", receipt)
	}
	if receipt.FileName != "2026-09 - Rent (1).jpg" || receipt.DriveURL != receipt.Files[0].DriveURL {
		t.Errorf("the top level fields do not describe the first file: %+v", receipt)
	}
	if receipt.Size != int64(len("first page")+len("second page")) {
		t.Errorf("size = %d, want both files together", receipt.Size)
	}

	done := text(t, fake.lastCall(t, "editMessageText"))
	if !strings.Contains(done, "2026-09 - Rent (2 archivos)") ||
		!strings.Contains(done, receipt.Files[0].DriveURL) || !strings.Contains(done, receipt.Files[1].DriveURL) {
		t.Errorf("the outcome does not name the album and link both files:\n%s", done)
	}
}

func TestAnAlbumSplitAcrossPollsWaitsForTheRest(t *testing.T) {
	ctx := context.Background()
	b, st, fake, _, _ := albumFixture(t)

	b.handleUpdate(ctx, albumPhoto(1, 100, "page-1"))
	b.settleAlbums(ctx)
	b.handleUpdate(ctx, albumPhoto(2, 101, "page-2"))
	b.settleAlbums(ctx)
	if got := len(fake.callsTo("sendMessage")); got != 0 {
		t.Fatalf("%d prompts sent before the album went quiet", got)
	}

	b.settleAlbums(ctx)
	pending, found := st.LatestPending(testChatID)
	if !found || len(pending.Files) != 2 {
		t.Fatalf("pending = %+v, want one confirmation holding both photos", pending)
	}
}

func TestAPeriodChangeRenamesEveryPage(t *testing.T) {
	ctx := context.Background()
	b, st, _, _, _ := albumFixture(t)

	b.handleUpdate(ctx, albumPhoto(1, 100, "page-1"))
	b.handleUpdate(ctx, albumPhoto(2, 101, "page-2"))
	b.settleAlbums(ctx)
	b.settleAlbums(ctx)

	pending, _ := st.LatestPending(testChatID)
	b.handleUpdate(ctx, callbackUpdate(3, "sh:"+pending.ID+":1"))

	shifted, _ := st.Pending(pending.ID)
	want := []string{"2026-10 - Rent (1).jpg", "2026-10 - Rent (2).jpg"}
	if got := fileNames(shifted.Files); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("names after moving the period = %v, want %v", got, want)
	}
}

func TestAFileTheAlbumCannotArchiveIsLeftOut(t *testing.T) {
	ctx := context.Background()
	b, st, fake, _, _ := albumFixture(t)

	document := func(updateID, messageID int64, fileID, name, mime string) telegram.Update {
		return telegram.Update{UpdateID: updateID, Message: &telegram.Message{
			MessageID:    messageID,
			From:         &telegram.User{ID: 7, FirstName: "Damian"},
			Chat:         telegram.Chat{ID: testChatID, Type: "supergroup"},
			MediaGroupID: "album-2",
			Document:     &telegram.Document{FileID: fileID, FileName: name, MimeType: mime, FileSize: 4096},
		}}
	}
	b.handleUpdate(ctx, document(1, 100, "doc-1", "comprobante.pdf", "application/pdf"))
	b.handleUpdate(ctx, document(2, 101, "doc-2", "notas.txt", "text/plain"))
	b.settleAlbums(ctx)
	b.settleAlbums(ctx)

	replies := fake.callsTo("sendMessage")
	if len(replies) != 2 {
		t.Fatalf("%d messages, want the rejection and one prompt", len(replies))
	}
	if !strings.Contains(text(t, replies[0]), "text/plain") {
		t.Errorf("the rejection does not name the format: %q", text(t, replies[0]))
	}

	pending, found := st.LatestPending(testChatID)
	if !found || len(pending.Files) != 1 {
		t.Fatalf("pending = %+v, want only the PDF", pending)
	}
	// A receipt left with one file is named like any single receipt.
	if pending.Files[0].FileName != "2026-09 - Rent.pdf" {
		t.Errorf("file name = %q, want the plain template name", pending.Files[0].FileName)
	}
}

func TestResendSendsEveryPageOfAnAlbum(t *testing.T) {
	ctx := context.Background()
	b, st, fake, archiver, messenger := albumFixture(t)
	messenger.err = errors.New("the phone is offline")

	b.handleUpdate(ctx, albumPhoto(1, 100, "page-1"))
	b.handleUpdate(ctx, albumPhoto(2, 101, "page-2"))
	b.settleAlbums(ctx)
	b.settleAlbums(ctx)
	pending, _ := st.LatestPending(testChatID)
	b.handleUpdate(ctx, callbackUpdate(3, "ok:"+pending.ID))

	if receipt, _ := st.ReceiptFor("2026-09"); receipt.Status != store.StatusArchived {
		t.Fatalf("status = %q, want archived after the failed delivery", receipt.Status)
	}

	messenger.err = nil
	downloads := fake.downloadCount()
	b.handleUpdate(ctx, commandUpdate(4, "/resend"))

	delivered := messenger.delivered()
	if len(delivered) != 2 {
		t.Fatalf("%d photos resent, want both pages", len(delivered))
	}
	if string(delivered[0].Attachment.Data) != "first page" || string(delivered[1].Attachment.Data) != "second page" {
		t.Errorf("resent %q then %q, want the pages in order", delivered[0].Attachment.Data, delivered[1].Attachment.Data)
	}
	if fake.downloadCount() != downloads || len(archiver.sets) != 1 {
		t.Error("the resend did not read the pages back from Drive")
	}
	if receipt, _ := st.ReceiptFor("2026-09"); receipt.Status != store.StatusDelivered {
		t.Errorf("status = %q, want delivered after the resend", receipt.Status)
	}
	if reply := text(t, fake.lastCall(t, "sendMessage")); !strings.Contains(reply, "2026-09 - Rent (2 archivos)") {
		t.Errorf("the resend reply does not name the album: %q", reply)
	}
}

// TestThePollingLoopSettlesAnAlbum drives Run itself: after an album arrives
// it must poll briefly rather than sit in a long poll, and turn the album into
// one prompt once a poll comes back empty.
func TestThePollingLoopSettlesAnAlbum(t *testing.T) {
	b, _, fake, _, _ := albumFixture(t)
	fake.batches = [][]telegram.Update{
		{}, // the backlog skip at start-up
		{albumPhoto(1, 100, "page-1"), albumPhoto(2, 101, "page-2")},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for len(fake.callsTo("sendMessage")) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}

	prompts := fake.callsTo("sendMessage")
	if len(prompts) != 1 {
		t.Fatalf("%d prompts, want one for the album", len(prompts))
	}
	if !strings.Contains(text(t, prompts[0]), "2026-09 - Rent (2).jpg") {
		t.Errorf("the prompt does not hold the second photo:\n%s", text(t, prompts[0]))
	}

	polls := fake.callsTo("getUpdates")
	if len(polls) < 3 {
		t.Fatalf("%d polls, want at least the backlog, the album and the settling one", len(polls))
	}
	if wait, _ := polls[2]["timeout"].(float64); time.Duration(wait)*time.Second != albumWait {
		t.Errorf("the poll after the album waited %vs, want the short album wait", polls[2]["timeout"])
	}
}
