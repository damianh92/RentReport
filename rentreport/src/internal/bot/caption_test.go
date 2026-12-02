package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"rentreport/internal/store"
	"rentreport/internal/telegram"
)

// textUpdate builds a plain message, optionally replying to another one.
func textUpdate(updateID int64, body string, replyTo int64) telegram.Update {
	msg := &telegram.Message{
		MessageID: 500 + updateID,
		From:      &telegram.User{ID: 7, FirstName: "Damian"},
		Chat:      telegram.Chat{ID: testChatID, Type: "supergroup"},
		Text:      body,
	}
	if replyTo != 0 {
		msg.ReplyToMessage = &telegram.Message{MessageID: replyTo}
	}
	return telegram.Update{UpdateID: updateID, Message: msg}
}

// captionFixture is a bot holding one photo waiting for confirmation.
func captionFixture(t *testing.T) (*Bot, *store.Store, *fakeTelegram, *fakeMessenger, store.Pending) {
	t.Helper()

	fake := newFakeTelegram([]byte("the scanned receipt"))
	now := time.Date(2026, time.September, 5, 10, 0, 0, 0, time.UTC)
	messenger := newFakeMessenger()
	b, st := newTestBotWith(t, fake, now, newFakeArchiver(), messenger)

	b.handleUpdate(context.Background(), photoUpdate(1))
	pending, found := st.LatestPending(testChatID)
	if !found {
		t.Fatal("the photo did not produce a confirmation")
	}
	return b, st, fake, messenger, pending
}

// buttons flattens the keyboard of a call into its callback data.
func buttons(t *testing.T, call map[string]any) []string {
	t.Helper()

	markup, _ := call["reply_markup"].(map[string]any)
	rows, _ := markup["inline_keyboard"].([]any)
	var data []string
	for _, row := range rows {
		for _, button := range row.([]any) {
			data = append(data, button.(map[string]any)["callback_data"].(string))
		}
	}
	return data
}

func TestTheCaptionCanBeEditedForOneReceipt(t *testing.T) {
	ctx := context.Background()
	b, st, fake, messenger, pending := captionFixture(t)

	prompt := text(t, fake.lastCall(t, "sendMessage"))
	if !strings.Contains(prompt, "Comprobante de septiembre 2026") {
		t.Errorf("the prompt does not show the caption that will be sent:\n%s", prompt)
	}

	b.handleUpdate(ctx, callbackUpdate(2, "tx:"+pending.ID))

	ask := fake.lastCall(t, "sendMessage")
	markup, _ := ask["reply_markup"].(map[string]any)
	if markup["force_reply"] != true {
		t.Fatalf("the caption question does not ask for a reply: %v", ask)
	}
	if !strings.Contains(text(t, ask), "Comprobante de septiembre 2026") {
		t.Errorf("the question does not show the current caption: %q", text(t, ask))
	}
	waiting, _ := st.Pending(pending.ID)
	if waiting.CaptionAskMsgID == 0 {
		t.Fatal("the bot is not waiting for the caption")
	}

	b.handleUpdate(ctx, textUpdate(3, "  Pago de {MONTH}, va con el ajuste  ", waiting.CaptionAskMsgID))

	edited, _ := st.Pending(pending.ID)
	if edited.Caption != "Pago de {MONTH}, va con el ajuste" || edited.CaptionAskMsgID != 0 {
		t.Fatalf("pending = %+v, want the trimmed caption and no question open", edited)
	}

	redrawn := fake.lastCall(t, "editMessageText")
	if !strings.Contains(text(t, redrawn), "Pago de septiembre, va con el ajuste (editado)") {
		t.Errorf("the prompt does not show the edited caption:\n%s", text(t, redrawn))
	}
	if !strings.Contains(strings.Join(buttons(t, redrawn), " "), "tr:"+pending.ID) {
		t.Errorf("the prompt offers no way back to the original caption: %v", buttons(t, redrawn))
	}

	b.handleUpdate(ctx, callbackUpdate(4, "ok:"+pending.ID))
	delivered := messenger.delivered()
	if len(delivered) != 1 || delivered[0].Caption != "Pago de septiembre, va con el ajuste" {
		t.Fatalf("delivered %+v, want the edited caption", delivered)
	}

	receipt, _ := st.ReceiptFor("2026-09")
	if receipt.Caption != "Pago de {MONTH}, va con el ajuste" {
		t.Errorf("receipt caption = %q, want the edited one kept for a resend", receipt.Caption)
	}
	b.handleUpdate(ctx, commandUpdate(5, "/resend"))
	if delivered := messenger.delivered(); len(delivered) != 2 || delivered[1].Caption != delivered[0].Caption {
		t.Errorf("the resend said %q, want the same caption as the original send", delivered[len(delivered)-1].Caption)
	}
}

func TestReplyingToThePromptEditsTheCaption(t *testing.T) {
	ctx := context.Background()
	b, st, _, _, pending := captionFixture(t)

	b.handleUpdate(ctx, textUpdate(2, "Va con dos días de demora", pending.PromptMsgID))

	if edited, _ := st.Pending(pending.ID); edited.Caption != "Va con dos días de demora" {
		t.Errorf("caption = %q, want the reply", edited.Caption)
	}
}

func TestChatterInTheGroupIsNotACaption(t *testing.T) {
	ctx := context.Background()
	b, st, fake, _, pending := captionFixture(t)
	before := len(fake.callsTo("sendMessage"))

	b.handleUpdate(ctx, textUpdate(2, "¿Ya pagaste la luz?", 0))
	b.handleUpdate(ctx, textUpdate(3, "Sí", 999))

	if edited, _ := st.Pending(pending.ID); edited.Caption != "" {
		t.Errorf("caption = %q, want an unrelated message ignored", edited.Caption)
	}
	if got := len(fake.callsTo("sendMessage")); got != before {
		t.Errorf("the bot answered %d unrelated messages", got-before)
	}
}

func TestTheOriginalCaptionCanBeRestored(t *testing.T) {
	ctx := context.Background()
	b, st, fake, messenger, pending := captionFixture(t)

	b.handleUpdate(ctx, textUpdate(2, "Texto puntual", pending.PromptMsgID))
	b.handleUpdate(ctx, callbackUpdate(3, "tr:"+pending.ID))

	restored, _ := st.Pending(pending.ID)
	if restored.Caption != "" {
		t.Fatalf("caption = %q, want the configured one back", restored.Caption)
	}
	if strings.Contains(strings.Join(buttons(t, fake.lastCall(t, "editMessageText")), " "), "tr:") {
		t.Error("the restore button is still offered with nothing to restore")
	}

	b.handleUpdate(ctx, callbackUpdate(4, "ok:"+pending.ID))
	if delivered := messenger.delivered(); len(delivered) != 1 || delivered[0].Caption != "Comprobante de septiembre 2026" {
		t.Errorf("delivered %+v, want the configured caption", delivered)
	}
}
