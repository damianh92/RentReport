package bot

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"rentreport/internal/period"
	"rentreport/internal/store"
	"rentreport/internal/telegram"
)

// handleUpdate dispatches one update. A panic in a handler must not take the
// polling loop down with it.
func (b *Bot) handleUpdate(ctx context.Context, update telegram.Update) {
	defer func() {
		if recovered := recover(); recovered != nil {
			b.log.Error("update handler panicked", "panic", recovered, "update_id", update.UpdateID)
		}
	}()

	if update.CallbackQuery != nil {
		b.handleCallback(ctx, update.CallbackQuery)
		return
	}
	if msg := update.Incoming(); msg != nil {
		b.handleMessage(ctx, msg)
	}
}

func (b *Bot) handleMessage(ctx context.Context, msg *telegram.Message) {
	if msg.From != nil && msg.From.IsBot {
		return
	}
	if !b.authorized(ctx, msg) {
		return
	}

	switch {
	case strings.HasPrefix(strings.TrimSpace(msg.Text), "/"):
		b.handleCommand(ctx, msg)
	case msg.Document != nil || len(msg.Photo) > 0:
		b.handleReceipt(ctx, msg)
	}
}

// authorized keeps the bot bound to the configured chat. When no chat is
// configured yet it reports the ID once per chat, which is how the user
// discovers the value to put in the options.
func (b *Bot) authorized(ctx context.Context, msg *telegram.Message) bool {
	chatID := msg.Chat.ID

	if b.cfg.TelegramChatID == 0 {
		b.log.Warn("telegram_chat_id is not configured",
			"chat_id", chatID, "chat_type", msg.Chat.Type, "chat_title", msg.Chat.Title)

		if !b.announcedChats[chatID] {
			b.announcedChats[chatID] = true
			b.reply(ctx, msg, fmt.Sprintf(
				"Setup: this chat has ID %d.\n\nPut it in the telegram_chat_id option of the add-on and restart it. Until then I ignore everything.",
				chatID))
		}
		return false
	}

	if chatID != b.cfg.TelegramChatID {
		b.log.Warn("ignoring a message from an unauthorized chat", "chat_id", chatID)
		return false
	}
	return true
}

func (b *Bot) handleCommand(ctx context.Context, msg *telegram.Message) {
	fields := strings.Fields(strings.TrimSpace(msg.Text))
	if len(fields) == 0 {
		return
	}

	command := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	// Commands are addressed as /status@mybot in groups.
	if at := strings.Index(command, "@"); at >= 0 {
		command = command[:at]
	}
	args := fields[1:]

	switch command {
	case "start", "help":
		b.reply(ctx, msg, helpText)
	case "status":
		b.reply(ctx, msg, b.statusText())
	case "last":
		b.reply(ctx, msg, b.lastReceiptText())
	case "period":
		b.commandPeriod(ctx, msg, args)
	case "cancel":
		b.commandCancel(ctx, msg)
	case "resend":
		b.commandResend(ctx, msg, args)
	case "link":
		b.commandLink(ctx, msg)
	default:
		b.reply(ctx, msg, "I do not know that command. Send /help for the list.")
	}
}

// handleReceipt turns an incoming photo or document into a pending
// confirmation. Nothing leaves the device until the user presses Confirm.
func (b *Bot) handleReceipt(ctx context.Context, msg *telegram.Message) {
	src, err := classify(msg)
	if err != nil {
		if errors.Is(err, errNoAttachment) {
			return
		}
		b.reply(ctx, msg, fmt.Sprintf("I cannot archive this file: %v.\n\nSend a photo, an image file or a PDF.", err))
		return
	}

	current := period.For(b.now().In(b.cfg.Location()), b.cfg.RolloverDay)

	pending := store.Pending{
		ID:          newID(),
		ChatID:      msg.Chat.ID,
		SourceMsgID: msg.MessageID,
		FileID:      src.FileID,
		FileName:    b.archiveName(current, extensionFor(src)),
		MIMEType:    src.MIMEType,
		Kind:        string(src.Kind),
		Size:        src.Size,
		Period:      current.String(),
		RequestedBy: msg.From.Name(),
		CreatedAt:   b.now(),
	}

	sent, err := b.client.SendMessage(ctx, telegram.SendMessageParams{
		ChatID:           msg.Chat.ID,
		Text:             b.promptText(pending, src.Warning),
		ReplyToMessageID: msg.MessageID,
		Keyboard:         keyboardFor(pending.ID),
	})
	if err != nil {
		b.log.Error("sending the confirmation prompt failed", "error", err)
		return
	}

	pending.PromptMsgID = sent.MessageID
	if err := b.store.PutPending(pending); err != nil {
		b.log.Error("storing the pending confirmation failed", "error", err)
		b.editPrompt(ctx, pending, "I could not store this receipt, so the buttons would not survive a restart. Send it again.")
		return
	}

	b.changed()
	b.log.Info("receipt awaiting confirmation",
		"id", pending.ID, "period", pending.Period, "kind", pending.Kind, "size", pending.Size)
}

func (b *Bot) handleCallback(ctx context.Context, query *telegram.CallbackQuery) {
	action, id, arg, ok := parseCallback(query.Data)
	if !ok {
		b.answer(ctx, query.ID, "")
		return
	}

	pending, found := b.store.Pending(id)
	if !found {
		b.answer(ctx, query.ID, "This confirmation is no longer active.")
		if query.Message != nil {
			b.edit(ctx, query.Message.Chat.ID, query.Message.MessageID,
				"This confirmation is no longer active. Send the receipt again.")
		}
		return
	}

	switch action {
	case "sh":
		b.shiftPeriod(ctx, query, pending, arg)
	case "ok":
		b.confirm(ctx, query, pending)
	case "no":
		b.cancel(ctx, query, pending)
	default:
		b.answer(ctx, query.ID, "")
	}
}

// shiftPeriod moves a pending receipt one month back or forward.
func (b *Bot) shiftPeriod(ctx context.Context, query *telegram.CallbackQuery, pending store.Pending, arg string) {
	delta, err := strconv.Atoi(arg)
	if err != nil {
		b.answer(ctx, query.ID, "")
		return
	}

	current, err := period.Parse(pending.Period)
	if err != nil {
		b.answer(ctx, query.ID, "")
		return
	}

	if delta > 0 {
		current = current.Next()
	} else {
		current = current.Previous()
	}

	b.applyPeriod(ctx, pending, current)
	b.answer(ctx, query.ID, current.Format("{MONTH} {YYYY}", b.cfg.Locale))
}

// applyPeriod rewrites the period of a pending receipt and refreshes the
// confirmation prompt.
func (b *Bot) applyPeriod(ctx context.Context, pending store.Pending, target period.Period) {
	pending.Period = target.String()
	pending.FileName = b.archiveName(target, filepath.Ext(pending.FileName))

	if err := b.store.PutPending(pending); err != nil {
		b.log.Error("updating the pending confirmation failed", "error", err)
		return
	}

	if err := b.client.EditMessage(ctx, pending.ChatID, pending.PromptMsgID,
		b.promptText(pending, ""), keyboardFor(pending.ID)); err != nil {
		b.log.Warn("refreshing the confirmation prompt failed", "error", err)
	}
}

func (b *Bot) confirm(ctx context.Context, query *telegram.CallbackQuery, pending store.Pending) {
	b.answer(ctx, query.ID, "Working on it")

	// Drop the pending entry first so a double tap cannot run the pipeline
	// twice.
	if err := b.store.DeletePending(pending.ID); err != nil {
		b.log.Warn("clearing the pending confirmation failed", "error", err)
	}

	b.editPrompt(ctx, pending, fmt.Sprintf("Working on %s …", pending.FileName))
	b.process(ctx, pending)
}

func (b *Bot) cancel(ctx context.Context, query *telegram.CallbackQuery, pending store.Pending) {
	if err := b.store.DeletePending(pending.ID); err != nil {
		b.log.Warn("clearing the pending confirmation failed", "error", err)
	}
	b.changed()
	b.answer(ctx, query.ID, "Cancelled")
	b.editPrompt(ctx, pending, "Cancelled. Nothing was uploaded or sent.")
}

// process runs the download, archive and delivery stages and reports the
// outcome by rewriting the confirmation message.
func (b *Bot) process(ctx context.Context, pending store.Pending) {
	// Whatever the outcome, the pending count and possibly the history moved.
	defer b.changed()

	log := b.log.With("id", pending.ID, "period", pending.Period)

	data, err := b.client.Download(ctx, pending.FileID)
	if err != nil {
		log.Error("downloading the receipt failed", "error", err)
		b.editPrompt(ctx, pending, "Could not download the receipt from Telegram:\n"+err.Error())
		return
	}
	log.Info("receipt downloaded", "bytes", len(data), "file_name", pending.FileName)

	attachment := Attachment{
		Kind:     Kind(pending.Kind),
		FileName: pending.FileName,
		MIMEType: pending.MIMEType,
		Data:     data,
	}

	if !b.archiver.Available() {
		b.editPrompt(ctx, pending, fmt.Sprintf(
			"Downloaded %s (%s), but nothing was uploaded or sent.\n\n%s",
			attachment.FileName, humanSize(int64(len(data))),
			reasonFor(b.archiver, "Google Drive is not available.")))
		return
	}

	result, err := b.archiver.Archive(ctx, pending.Period, attachment)
	if err != nil {
		log.Error("archiving the receipt failed", "error", err)
		b.editPrompt(ctx, pending, "Google Drive upload failed, so nothing was sent over WhatsApp:\n"+err.Error())
		return
	}
	log.Info("receipt archived", "drive_file_id", result.FileID)

	receipt := store.Receipt{
		Period:      pending.Period,
		FileName:    attachment.FileName,
		MIMEType:    attachment.MIMEType,
		Size:        int64(len(data)),
		DriveFileID: result.FileID,
		DriveURL:    result.URL,
		ArchivedAt:  b.now(),
		Status:      store.StatusArchived,
	}
	if err := b.store.AddReceipt(receipt); err != nil {
		log.Warn("recording the receipt failed", "error", err)
	}

	if !b.messenger.Available() {
		b.editPrompt(ctx, pending, fmt.Sprintf(
			"Archived %s in Drive.\n%s\n\nIt was not forwarded: %s",
			attachment.FileName, result.URL,
			reasonFor(b.messenger, "WhatsApp is not available.")))
		return
	}

	caption := b.captionFor(pending.Period)
	if err := b.messenger.Send(ctx, b.cfg.WhatsAppRecipient, caption, attachment); err != nil {
		log.Error("WhatsApp delivery failed", "error", err)

		receipt.Error = err.Error()
		if addErr := b.store.AddReceipt(receipt); addErr != nil {
			log.Warn("recording the receipt failed", "error", addErr)
		}

		b.editPrompt(ctx, pending, fmt.Sprintf(
			"Archived %s in Drive.\n%s\n\nWhatsApp delivery failed: %v\nUse /resend to try again without uploading it twice.",
			attachment.FileName, result.URL, err))
		return
	}

	delivered := b.now()
	receipt.DeliveredAt = &delivered
	receipt.Status = store.StatusDelivered
	if err := b.store.AddReceipt(receipt); err != nil {
		log.Warn("recording the receipt failed", "error", err)
	}
	log.Info("receipt delivered", "recipient", b.cfg.WhatsAppRecipient)

	b.editPrompt(ctx, pending, fmt.Sprintf(
		"Done.\n\nArchived %s in Drive and sent to %s at %s.\n%s",
		attachment.FileName,
		b.cfg.WhatsAppRecipient,
		delivered.In(b.cfg.Location()).Format("15:04"),
		result.URL))
}

// ---------------------------------------------------------------------------
// Commands
// ---------------------------------------------------------------------------

func (b *Bot) commandPeriod(ctx context.Context, msg *telegram.Message, args []string) {
	if len(args) == 0 {
		b.reply(ctx, msg, "Use /period YYYY-MM, for example /period 2026-09.")
		return
	}

	target, err := period.Parse(args[0])
	if err != nil {
		b.reply(ctx, msg, fmt.Sprintf("%v. Use /period YYYY-MM, for example /period 2026-09.", err))
		return
	}

	pending, found := b.store.LatestPending(msg.Chat.ID)
	if !found {
		b.reply(ctx, msg, "No receipt is waiting for confirmation. Send one first.")
		return
	}

	b.applyPeriod(ctx, pending, target)
	b.reply(ctx, msg, fmt.Sprintf("Period set to %s.", target.Format("{MONTH} {YYYY}", b.cfg.Locale)))
}

func (b *Bot) commandCancel(ctx context.Context, msg *telegram.Message) {
	pending, found := b.store.LatestPending(msg.Chat.ID)
	if !found {
		b.reply(ctx, msg, "Nothing to cancel.")
		return
	}

	if err := b.store.DeletePending(pending.ID); err != nil {
		b.log.Warn("clearing the pending confirmation failed", "error", err)
	}
	b.changed()
	b.editPrompt(ctx, pending, "Cancelled. Nothing was uploaded or sent.")
	b.reply(ctx, msg, "Cancelled.")
}

// commandResend sends an archived receipt again without uploading anything a
// second time: the bytes are read back from Drive.
func (b *Bot) commandResend(ctx context.Context, msg *telegram.Message, args []string) {
	defer b.changed()

	receipt, ok := b.receiptToResend(ctx, msg, args)
	if !ok {
		return
	}

	if !b.messenger.Available() {
		b.reply(ctx, msg, reasonFor(b.messenger, "WhatsApp is not available."))
		return
	}
	fetcher, ok := b.archiver.(Fetcher)
	if !ok || receipt.DriveFileID == "" {
		b.reply(ctx, msg, "That receipt is not in Drive, so there is nothing to read back. Send it again instead.")
		return
	}

	b.reply(ctx, msg, fmt.Sprintf("Reading %s back from Drive …", receipt.FileName))

	data, err := fetcher.Fetch(ctx, receipt.DriveFileID)
	if err != nil {
		b.log.Error("reading the receipt back from drive failed", "error", err, "period", receipt.Period)
		b.reply(ctx, msg, "Could not read the receipt back from Drive:\n"+err.Error())
		return
	}

	attachment := Attachment{
		Kind:     kindOf(receipt.MIMEType),
		FileName: receipt.FileName,
		MIMEType: receipt.MIMEType,
		Data:     data,
	}

	if err := b.messenger.Send(ctx, b.cfg.WhatsAppRecipient, b.captionFor(receipt.Period), attachment); err != nil {
		b.log.Error("resending the receipt failed", "error", err, "period", receipt.Period)

		receipt.Error = err.Error()
		if addErr := b.store.AddReceipt(receipt); addErr != nil {
			b.log.Warn("recording the receipt failed", "error", addErr)
		}
		b.reply(ctx, msg, "WhatsApp delivery failed:\n"+err.Error())
		return
	}

	delivered := b.now()
	receipt.DeliveredAt = &delivered
	receipt.Status = store.StatusDelivered
	receipt.Error = ""
	if err := b.store.AddReceipt(receipt); err != nil {
		b.log.Warn("recording the receipt failed", "error", err)
	}
	b.log.Info("receipt resent", "period", receipt.Period, "recipient", b.cfg.WhatsAppRecipient)

	b.reply(ctx, msg, fmt.Sprintf("Sent %s to %s.", receipt.FileName, b.cfg.WhatsAppRecipient))
}

// receiptToResend picks the receipt /resend refers to: the one of the period
// given as an argument, or the most recent one.
func (b *Bot) receiptToResend(ctx context.Context, msg *telegram.Message, args []string) (store.Receipt, bool) {
	if len(args) == 0 {
		receipt, found := b.store.LatestReceipt()
		if !found {
			b.reply(ctx, msg, "No receipt has been archived yet.")
			return store.Receipt{}, false
		}
		return receipt, true
	}

	target, err := period.Parse(args[0])
	if err != nil {
		b.reply(ctx, msg, fmt.Sprintf("%v. Use /resend YYYY-MM, or /resend on its own for the last one.", err))
		return store.Receipt{}, false
	}

	receipt, found := b.store.ReceiptFor(target.String())
	if !found {
		b.reply(ctx, msg, fmt.Sprintf("No receipt was archived for %s.", target))
		return store.Receipt{}, false
	}
	return receipt, true
}

// commandLink starts the WhatsApp pairing. The QR code itself can only be
// shown on the panel: it has to be scanned by the phone this chat is on.
func (b *Bot) commandLink(ctx context.Context, msg *telegram.Message) {
	if b.messenger.Available() {
		b.reply(ctx, msg, "WhatsApp is already linked. Unlink it from the RentReport panel first if you want to use another phone.")
		return
	}

	linker, ok := b.messenger.(Linker)
	if !ok {
		b.reply(ctx, msg, reasonFor(b.messenger, "WhatsApp is not available."))
		return
	}

	if err := linker.Link(); err != nil {
		b.reply(ctx, msg, "Could not start the linking: "+err.Error())
		return
	}
	b.reply(ctx, msg, "Open the RentReport panel in Home Assistant and scan the QR code with WhatsApp on your phone (Settings, Linked devices).")
}

// Notify sends an unprompted message to the configured chat. It is how a
// broken WhatsApp session reaches the user instead of sitting in the log.
func (b *Bot) Notify(ctx context.Context, text string) {
	if b.cfg.TelegramChatID == 0 {
		return
	}
	if _, err := b.client.SendMessage(ctx, telegram.SendMessageParams{
		ChatID: b.cfg.TelegramChatID,
		Text:   text,
	}); err != nil {
		b.log.Warn("sending a notification failed", "error", err)
	}
}

// kindOf maps a stored MIME type back onto a pipeline kind.
func kindOf(mimeType string) Kind {
	if strings.EqualFold(mimeType, "application/pdf") {
		return KindPDF
	}
	return KindImage
}

func (b *Bot) statusText() string {
	now := b.now().In(b.cfg.Location())
	current := period.For(now, b.cfg.RolloverDay)

	var sb strings.Builder
	sb.WriteString("RentReport status\n\nSetup\n")
	for _, check := range b.cfg.Checks() {
		sb.WriteString(fmt.Sprintf("  %s %s\n", mark(check.OK), check.Name))
	}

	sb.WriteString("\nPipeline\n")
	sb.WriteString(stageLine("Google Drive", b.archiver))
	sb.WriteString(stageLine("WhatsApp", b.messenger))

	sb.WriteString("\nPeriod\n")
	sb.WriteString(fmt.Sprintf("  Now:     %s (%s)\n", now.Format("2006-01-02 15:04"), b.cfg.Timezone))
	sb.WriteString(fmt.Sprintf("  Current: %s (%s)\n", current.Format("{MONTH} {YYYY}", b.cfg.Locale), current))
	sb.WriteString(fmt.Sprintf("  Rollover on day %d\n", b.cfg.RolloverDay))

	sb.WriteString(fmt.Sprintf("\nPending confirmations: %d\n", b.store.PendingCount()))
	sb.WriteString(fmt.Sprintf("Archived receipts: %d", len(b.store.Receipts())))
	return sb.String()
}

func (b *Bot) lastReceiptText() string {
	receipt, found := b.store.LatestReceipt()
	if !found {
		return "No receipt has been archived yet."
	}

	label := receipt.Period
	if parsed, err := period.Parse(receipt.Period); err == nil {
		label = parsed.Format("{MONTH} {YYYY}", b.cfg.Locale)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Last receipt: %s (%s)\n", label, receipt.Period))
	sb.WriteString(fmt.Sprintf("File:      %s (%s)\n", receipt.FileName, humanSize(receipt.Size)))
	sb.WriteString(fmt.Sprintf("Archived:  %s\n", receipt.ArchivedAt.In(b.cfg.Location()).Format("2006-01-02 15:04")))
	if receipt.DeliveredAt != nil {
		sb.WriteString(fmt.Sprintf("Delivered: %s\n", receipt.DeliveredAt.In(b.cfg.Location()).Format("2006-01-02 15:04")))
	} else {
		sb.WriteString("Delivered: not yet\n")
	}
	if receipt.DriveURL != "" {
		sb.WriteString(receipt.DriveURL)
	}
	if receipt.Error != "" {
		sb.WriteString("\nLast error: " + receipt.Error)
	}
	return strings.TrimRight(sb.String(), "\n")
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// archiveName renders the file name a receipt is stored under.
func (b *Bot) archiveName(p period.Period, extension string) string {
	return p.Format(b.cfg.FilenameTemplate, b.cfg.Locale) + extension
}

// captionFor renders the WhatsApp caption of a period.
func (b *Bot) captionFor(rawPeriod string) string {
	parsed, err := period.Parse(rawPeriod)
	if err != nil {
		return b.cfg.WhatsAppCaption
	}
	return parsed.Format(b.cfg.WhatsAppCaption, b.cfg.Locale)
}

// promptText renders the confirmation message of a pending receipt.
func (b *Bot) promptText(pending store.Pending, warning string) string {
	label, year := pending.Period, b.now().Year()
	if parsed, err := period.Parse(pending.Period); err == nil {
		label = parsed.Format("{MONTH} {YYYY}", b.cfg.Locale)
		year = parsed.Year
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Rent receipt — %s\n\n", label))
	sb.WriteString(fmt.Sprintf("File:      %s (%s)\n", pending.FileName, humanSize(pending.Size)))
	sb.WriteString(fmt.Sprintf("Drive:     %s/%d\n", b.cfg.DriveFolderName, year))
	sb.WriteString(fmt.Sprintf("WhatsApp:  %s\n", b.cfg.WhatsAppRecipient))
	if pending.RequestedBy != "" {
		sb.WriteString(fmt.Sprintf("From:      %s\n", pending.RequestedBy))
	}

	if existing, ok := b.store.ReceiptFor(pending.Period); ok {
		sb.WriteString(fmt.Sprintf("\n⚠ A receipt for %s was already archived on %s. Confirming replaces it.\n",
			pending.Period, existing.ArchivedAt.In(b.cfg.Location()).Format("2006-01-02")))
	}
	if warning != "" {
		sb.WriteString("\n⚠ " + warning + "\n")
	}

	sb.WriteString("\nConfirm to archive it in Drive and forward it over WhatsApp.")
	return sb.String()
}

func (b *Bot) reply(ctx context.Context, msg *telegram.Message, text string) {
	_, err := b.client.SendMessage(ctx, telegram.SendMessageParams{
		ChatID:           msg.Chat.ID,
		Text:             text,
		ReplyToMessageID: msg.MessageID,
	})
	if err != nil {
		b.log.Warn("sending a reply failed", "error", err)
	}
}

// editPrompt rewrites the confirmation message and removes its buttons.
func (b *Bot) editPrompt(ctx context.Context, pending store.Pending, text string) {
	if pending.PromptMsgID == 0 {
		return
	}
	b.edit(ctx, pending.ChatID, pending.PromptMsgID, text)
}

func (b *Bot) edit(ctx context.Context, chatID, messageID int64, text string) {
	if err := b.client.EditMessage(ctx, chatID, messageID, text, nil); err != nil {
		b.log.Warn("editing a message failed", "error", err)
	}
}

func (b *Bot) answer(ctx context.Context, callbackID, text string) {
	if err := b.client.AnswerCallback(ctx, callbackID, text); err != nil {
		b.log.Warn("answering a callback failed", "error", err)
	}
}

func mark(ok bool) string {
	if ok {
		return "✅"
	}
	return "✖"
}

// stageLine renders one pipeline stage for /status, naming what is missing.
func stageLine(name string, stage interface{ Available() bool }) string {
	if stage.Available() {
		return fmt.Sprintf("  %s %s\n", mark(true), name)
	}
	return fmt.Sprintf("  %s %s — %s\n", mark(false), name, reasonFor(stage, "not available"))
}

// Compile time guard: the placeholder stages must satisfy their interfaces.
var (
	_ Archiver  = UnwiredArchiver{}
	_ Messenger = UnwiredMessenger{}
)
