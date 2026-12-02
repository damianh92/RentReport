package bot

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"rentreport/internal/lang"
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
		// The photos of an album arrive one message each; they are one
		// receipt, so they wait for each other.
		if msg.MediaGroupID != "" {
			b.collect(msg)
			return
		}
		b.handleReceipt(ctx, []*telegram.Message{msg})
	case strings.TrimSpace(msg.Text) != "":
		b.handleText(ctx, msg)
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
			b.reply(ctx, msg, b.t.T("bot.chat_id", chatID))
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

	typed := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	// Commands are addressed as /status@mybot in groups.
	if at := strings.Index(typed, "@"); at >= 0 {
		typed = typed[:at]
	}
	args := fields[1:]

	// The command names of every language resolve to the same action, so
	// changing the locale option does not break what the user is used to
	// typing. /start is Telegram's own and belongs to no language.
	action, known := lang.Action(typed)
	if typed == "start" {
		action, known = "help", true
	}
	if !known {
		b.reply(ctx, msg, b.t.T("bot.unknown_command"))
		return
	}

	switch action {
	case "help":
		b.reply(ctx, msg, b.t.T("bot.help"))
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
	}
}

// handleReceipt turns incoming photos or documents into one pending
// confirmation: a single message, or every message of an album. Nothing
// leaves the device until the user presses Confirm.
func (b *Bot) handleReceipt(ctx context.Context, messages []*telegram.Message) {
	sort.Slice(messages, func(i, j int) bool { return messages[i].MessageID < messages[j].MessageID })

	var (
		files   []store.PendingFile
		first   *telegram.Message
		warning lang.Ref
	)
	for _, msg := range messages {
		src, rejected, err := classify(msg)
		if err != nil {
			// A file that cannot be archived is turned down on its own; the
			// rest of the album still goes through.
			if !errors.Is(err, errNoAttachment) {
				b.reply(ctx, msg, b.t.Render(rejected))
			}
			continue
		}
		if first == nil {
			first = msg
		}
		if warning.IsZero() {
			warning = src.Warning
		}
		files = append(files, store.PendingFile{
			FileID:   src.FileID,
			FileName: extensionFor(src),
			MIMEType: src.MIMEType,
			Kind:     string(src.Kind),
			Size:     src.Size,
		})
	}
	if first == nil {
		return
	}

	current := period.For(b.now().In(b.cfg.Location()), b.cfg.RolloverDay)

	pending := store.Pending{
		ID:          newID(),
		ChatID:      first.Chat.ID,
		SourceMsgID: first.MessageID,
		Files:       files,
		RequestedBy: first.From.Name(),
		CreatedAt:   b.now(),
	}
	b.setPeriod(&pending, current)

	sent, err := b.client.SendMessage(ctx, telegram.SendMessageParams{
		ChatID:           first.Chat.ID,
		Text:             b.promptText(pending, warning),
		ReplyToMessageID: first.MessageID,
		Keyboard:         keyboardFor(b.t, pending),
	})
	if err != nil {
		b.log.Error("sending the confirmation prompt failed", "error", err)
		return
	}

	pending.PromptMsgID = sent.MessageID
	if err := b.store.PutPending(pending); err != nil {
		b.log.Error("storing the pending confirmation failed", "error", err)
		b.editPrompt(ctx, pending, b.t.T("bot.store_failed"))
		return
	}

	b.changed()
	b.log.Info("receipt awaiting confirmation",
		"id", pending.ID, "period", pending.Period, "files", len(pending.Files), "size", pending.Size())
}

func (b *Bot) handleCallback(ctx context.Context, query *telegram.CallbackQuery) {
	action, id, arg, ok := parseCallback(query.Data)
	if !ok {
		b.answer(ctx, query.ID, "")
		return
	}

	pending, found := b.store.Pending(id)
	if !found {
		b.answer(ctx, query.ID, b.t.T("bot.expired.short"))
		if query.Message != nil {
			b.edit(ctx, query.Message.Chat.ID, query.Message.MessageID, b.t.T("bot.expired.long"))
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
	case "tx":
		b.askCaption(ctx, query, pending)
	case "tr":
		b.resetCaption(ctx, query, pending)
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
	b.setPeriod(&pending, target)

	if err := b.store.PutPending(pending); err != nil {
		b.log.Error("updating the pending confirmation failed", "error", err)
		return
	}

	b.refreshPrompt(ctx, pending)
}

// refreshPrompt redraws the confirmation message after the receipt changed,
// keeping its buttons.
func (b *Bot) refreshPrompt(ctx context.Context, pending store.Pending) {
	if err := b.client.EditMessage(ctx, pending.ChatID, pending.PromptMsgID,
		b.promptText(pending, lang.Ref{}), keyboardFor(b.t, pending)); err != nil {
		b.log.Warn("refreshing the confirmation prompt failed", "error", err)
	}
}

// askCaption asks for the WhatsApp caption of one receipt. The answer is a
// reply to the question, which handleText picks up.
func (b *Bot) askCaption(ctx context.Context, query *telegram.CallbackQuery, pending store.Pending) {
	b.answer(ctx, query.ID, "")

	sent, err := b.client.SendMessage(ctx, telegram.SendMessageParams{
		ChatID:           pending.ChatID,
		Text:             b.t.T("bot.caption.ask", b.captionFor(pending.Period, pending.Caption)),
		ReplyToMessageID: pending.PromptMsgID,
		ForceReply: &telegram.ForceReply{
			ForceReply:            true,
			InputFieldPlaceholder: b.t.T("bot.caption.placeholder"),
		},
	})
	if err != nil {
		b.log.Error("asking for the caption failed", "error", err)
		return
	}

	pending.CaptionAskMsgID = sent.MessageID
	if err := b.store.PutPending(pending); err != nil {
		b.log.Error("updating the pending confirmation failed", "error", err)
	}
}

// resetCaption goes back to the configured caption.
func (b *Bot) resetCaption(ctx context.Context, query *telegram.CallbackQuery, pending store.Pending) {
	pending.Caption = ""
	pending.CaptionAskMsgID = 0
	if err := b.store.PutPending(pending); err != nil {
		b.log.Error("updating the pending confirmation failed", "error", err)
		b.answer(ctx, query.ID, "")
		return
	}
	b.refreshPrompt(ctx, pending)
	b.answer(ctx, query.ID, b.t.T("bot.caption.reset"))
}

// handleText takes a plain message as the caption of a pending receipt when
// it answers one: a reply to the prompt or to the caption question, or any
// message while the bot is waiting for a caption. Other chatter in the group
// is left alone.
func (b *Bot) handleText(ctx context.Context, msg *telegram.Message) {
	var replyTo int64
	if msg.ReplyToMessage != nil {
		replyTo = msg.ReplyToMessage.MessageID
	}

	pending, found := b.store.PendingAnswering(msg.Chat.ID, replyTo)
	if !found {
		return
	}

	pending.Caption = strings.TrimSpace(msg.Text)
	pending.CaptionAskMsgID = 0
	if err := b.store.PutPending(pending); err != nil {
		b.log.Error("updating the pending confirmation failed", "error", err)
		b.reply(ctx, msg, b.t.T("bot.store_failed"))
		return
	}

	b.refreshPrompt(ctx, pending)
	b.reply(ctx, msg, b.t.T("bot.caption.set"))
	b.log.Info("caption edited for a pending receipt", "id", pending.ID)
}

func (b *Bot) confirm(ctx context.Context, query *telegram.CallbackQuery, pending store.Pending) {
	b.answer(ctx, query.ID, b.t.T("bot.working.answer"))

	// Drop the pending entry first so a double tap cannot run the pipeline
	// twice.
	if err := b.store.DeletePending(pending.ID); err != nil {
		b.log.Warn("clearing the pending confirmation failed", "error", err)
	}

	b.editPrompt(ctx, pending, b.t.T("bot.working.prompt", b.filesLabel(pending.Period, fileNames(pending.Files))))
	b.process(ctx, pending)
}

func (b *Bot) cancel(ctx context.Context, query *telegram.CallbackQuery, pending store.Pending) {
	if err := b.store.DeletePending(pending.ID); err != nil {
		b.log.Warn("clearing the pending confirmation failed", "error", err)
	}
	b.changed()
	b.answer(ctx, query.ID, b.t.T("bot.cancelled.short"))
	b.editPrompt(ctx, pending, b.t.T("bot.cancelled.long"))
}

// process runs the download, archive and delivery stages and reports the
// outcome by rewriting the confirmation message.
func (b *Bot) process(ctx context.Context, pending store.Pending) {
	// Whatever the outcome, the pending count and possibly the history moved.
	defer b.changed()

	log := b.log.With("id", pending.ID, "period", pending.Period)

	attachments := make([]Attachment, 0, len(pending.Files))
	var total int64
	for _, file := range pending.Files {
		data, err := b.client.Download(ctx, file.FileID)
		if err != nil {
			log.Error("downloading the receipt failed", "error", err, "file_name", file.FileName)
			b.editPrompt(ctx, pending, b.t.T("bot.process.download_failed", err.Error()))
			return
		}
		log.Info("receipt downloaded", "bytes", len(data), "file_name", file.FileName)

		total += int64(len(data))
		attachments = append(attachments, Attachment{
			Kind:     Kind(file.Kind),
			FileName: file.FileName,
			MIMEType: file.MIMEType,
			Data:     data,
		})
	}
	label := b.filesLabel(pending.Period, fileNames(pending.Files))

	if !b.archiver.Available() {
		b.editPrompt(ctx, pending, b.t.T("bot.process.not_archived",
			label, humanSize(b.t, total),
			b.t.Render(reasonFor(b.archiver, "stage.drive.unavailable"))))
		return
	}

	results, err := b.archiver.Archive(ctx, ArchiveSet{
		Period:      pending.Period,
		BaseName:    b.baseName(pending.Period),
		Attachments: attachments,
	})
	if err == nil && len(results) != len(attachments) {
		err = fmt.Errorf("drive returned %d results for %d files", len(results), len(attachments))
	}
	if err != nil {
		log.Error("archiving the receipt failed", "error", err)
		b.editPrompt(ctx, pending, b.t.T("bot.process.upload_failed", b.t.ErrorText(err)))
		return
	}
	log.Info("receipt archived", "drive_file_ids", archivedIDs(results))

	receipt := store.Receipt{
		Period:     pending.Period,
		Caption:    pending.Caption,
		ArchivedAt: b.now(),
		Status:     store.StatusArchived,
	}
	for i, attachment := range attachments {
		receipt.Files = append(receipt.Files, store.ReceiptFile{
			FileName:    attachment.FileName,
			MIMEType:    attachment.MIMEType,
			Size:        int64(len(attachment.Data)),
			DriveFileID: results[i].FileID,
			DriveURL:    results[i].URL,
		})
	}
	summarize(&receipt)
	if err := b.store.AddReceipt(receipt); err != nil {
		log.Warn("recording the receipt failed", "error", err)
	}
	links := driveLinks(receipt.Files)

	if !b.messenger.Available() {
		b.editPrompt(ctx, pending, b.t.T("bot.process.not_forwarded",
			label, links,
			b.t.Render(reasonFor(b.messenger, "stage.whatsapp.unavailable"))))
		return
	}

	if err := b.deliver(ctx, pending.Period, pending.Caption, attachments); err != nil {
		log.Error("WhatsApp delivery failed", "error", err)

		receipt.Error = err.Error()
		if addErr := b.store.AddReceipt(receipt); addErr != nil {
			log.Warn("recording the receipt failed", "error", addErr)
		}

		b.editPrompt(ctx, pending, b.t.T("bot.process.delivery_failed",
			label, links, b.t.ErrorText(err)))
		return
	}

	delivered := b.now()
	receipt.DeliveredAt = &delivered
	receipt.Status = store.StatusDelivered
	if err := b.store.AddReceipt(receipt); err != nil {
		log.Warn("recording the receipt failed", "error", err)
	}
	log.Info("receipt delivered", "recipient", b.cfg.WhatsAppRecipient)

	b.editPrompt(ctx, pending, b.t.T("bot.process.done",
		label,
		b.cfg.WhatsAppRecipient,
		delivered.In(b.cfg.Location()).Format("15:04"),
		links))
}

// deliver sends the files of a receipt over WhatsApp, in order. Only the first
// carries the caption, so the landlord reads it once above the photos.
func (b *Bot) deliver(ctx context.Context, rawPeriod, override string, attachments []Attachment) error {
	caption := b.captionFor(rawPeriod, override)
	for i, attachment := range attachments {
		if i > 0 {
			caption = ""
		}
		if err := b.messenger.Send(ctx, b.cfg.WhatsAppRecipient, caption, attachment); err != nil {
			if len(attachments) > 1 {
				return fmt.Errorf("file %d of %d: %w", i+1, len(attachments), err)
			}
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Commands
// ---------------------------------------------------------------------------

func (b *Bot) commandPeriod(ctx context.Context, msg *telegram.Message, args []string) {
	if len(args) == 0 {
		b.reply(ctx, msg, b.t.T("bot.period.usage"))
		return
	}

	target, err := period.Parse(args[0])
	if err != nil {
		b.reply(ctx, msg, b.t.T("bot.period.usage_error", b.t.ErrorText(err)))
		return
	}

	pending, found := b.store.LatestPending(msg.Chat.ID)
	if !found {
		b.reply(ctx, msg, b.t.T("bot.period.nothing"))
		return
	}

	b.applyPeriod(ctx, pending, target)
	b.reply(ctx, msg, b.t.T("bot.period.set", target.Format("{MONTH} {YYYY}", b.cfg.Locale)))
}

func (b *Bot) commandCancel(ctx context.Context, msg *telegram.Message) {
	pending, found := b.store.LatestPending(msg.Chat.ID)
	if !found {
		b.reply(ctx, msg, b.t.T("bot.cancel.nothing"))
		return
	}

	if err := b.store.DeletePending(pending.ID); err != nil {
		b.log.Warn("clearing the pending confirmation failed", "error", err)
	}
	b.changed()
	b.editPrompt(ctx, pending, b.t.T("bot.cancelled.long"))
	b.reply(ctx, msg, b.t.T("bot.cancelled.reply"))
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
		b.reply(ctx, msg, b.t.Render(reasonFor(b.messenger, "stage.whatsapp.unavailable")))
		return
	}
	parts := receipt.Parts()
	fetcher, ok := b.archiver.(Fetcher)
	if !ok || !allInDrive(parts) {
		b.reply(ctx, msg, b.t.T("bot.resend.not_in_drive"))
		return
	}

	label := b.filesLabel(receipt.Period, partNames(parts))
	b.reply(ctx, msg, b.t.T("bot.resend.reading", label))

	attachments := make([]Attachment, 0, len(parts))
	for _, part := range parts {
		data, err := fetcher.Fetch(ctx, part.DriveFileID)
		if err != nil {
			b.log.Error("reading the receipt back from drive failed", "error", err, "period", receipt.Period)
			b.reply(ctx, msg, b.t.T("bot.resend.read_failed", b.t.ErrorText(err)))
			return
		}
		attachments = append(attachments, Attachment{
			Kind:     kindOf(part.MIMEType),
			FileName: part.FileName,
			MIMEType: part.MIMEType,
			Data:     data,
		})
	}

	if err := b.deliver(ctx, receipt.Period, receipt.Caption, attachments); err != nil {
		b.log.Error("resending the receipt failed", "error", err, "period", receipt.Period)

		receipt.Error = err.Error()
		if addErr := b.store.AddReceipt(receipt); addErr != nil {
			b.log.Warn("recording the receipt failed", "error", addErr)
		}
		b.reply(ctx, msg, b.t.T("bot.resend.delivery_failed", b.t.ErrorText(err)))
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

	b.reply(ctx, msg, b.t.T("bot.resend.sent", label, b.cfg.WhatsAppRecipient))
}

// receiptToResend picks the receipt /resend refers to: the one of the period
// given as an argument, or the most recent one.
func (b *Bot) receiptToResend(ctx context.Context, msg *telegram.Message, args []string) (store.Receipt, bool) {
	if len(args) == 0 {
		receipt, found := b.store.LatestReceipt()
		if !found {
			b.reply(ctx, msg, b.t.T("bot.last.none"))
			return store.Receipt{}, false
		}
		return receipt, true
	}

	target, err := period.Parse(args[0])
	if err != nil {
		b.reply(ctx, msg, b.t.T("bot.resend.usage_error", b.t.ErrorText(err)))
		return store.Receipt{}, false
	}

	receipt, found := b.store.ReceiptFor(target.String())
	if !found {
		b.reply(ctx, msg, b.t.T("bot.resend.none_for_period", target.String()))
		return store.Receipt{}, false
	}
	return receipt, true
}

// commandLink starts the WhatsApp pairing. The QR code itself can only be
// shown on the panel: it has to be scanned by the phone this chat is on.
func (b *Bot) commandLink(ctx context.Context, msg *telegram.Message) {
	if b.messenger.Available() {
		b.reply(ctx, msg, b.t.T("bot.link.already"))
		return
	}

	linker, ok := b.messenger.(Linker)
	if !ok {
		b.reply(ctx, msg, b.t.Render(reasonFor(b.messenger, "stage.whatsapp.unavailable")))
		return
	}

	if err := linker.Link(); err != nil {
		b.reply(ctx, msg, b.t.T("bot.link.failed", b.t.ErrorText(err)))
		return
	}
	b.reply(ctx, msg, b.t.T("bot.link.scan"))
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
	sb.WriteString(b.t.T("bot.status.title"))
	sb.WriteString(b.t.T("bot.status.setup"))
	for _, check := range b.cfg.Checks() {
		sb.WriteString(fmt.Sprintf("  %s %s\n", mark(check.OK), b.t.Render(check.Name)))
	}

	sb.WriteString(b.t.T("bot.status.pipeline"))
	sb.WriteString(b.stageLine("bot.status.drive", b.archiver, "stage.drive.unavailable"))
	sb.WriteString(b.stageLine("bot.status.whatsapp", b.messenger, "stage.whatsapp.unavailable"))

	sb.WriteString(b.t.T("bot.status.period"))
	sb.WriteString(b.t.T("bot.status.now", now.Format("2006-01-02 15:04"), b.cfg.Timezone))
	sb.WriteString(b.t.T("bot.status.current", current.Format("{MONTH} {YYYY}", b.cfg.Locale), current.String()))
	sb.WriteString(b.t.T("bot.status.rollover", b.cfg.RolloverDay))

	sb.WriteString(b.t.T("bot.status.pending", b.store.PendingCount()))
	sb.WriteString(b.t.T("bot.status.receipts", len(b.store.Receipts())))
	return sb.String()
}

func (b *Bot) lastReceiptText() string {
	receipt, found := b.store.LatestReceipt()
	if !found {
		return b.t.T("bot.last.none")
	}

	label := receipt.Period
	if parsed, err := period.Parse(receipt.Period); err == nil {
		label = parsed.Format("{MONTH} {YYYY}", b.cfg.Locale)
	}

	var sb strings.Builder
	sb.WriteString(b.t.T("bot.last.period", label, receipt.Period))
	parts := receipt.Parts()
	for i, part := range parts {
		key := "bot.last.file"
		if i > 0 {
			key = "bot.file.more"
		}
		sb.WriteString(b.t.T(key, part.FileName, humanSize(b.t, part.Size)))
	}
	sb.WriteString(b.t.T("bot.last.archived", receipt.ArchivedAt.In(b.cfg.Location()).Format("2006-01-02 15:04")))
	if receipt.DeliveredAt != nil {
		sb.WriteString(b.t.T("bot.last.delivered", receipt.DeliveredAt.In(b.cfg.Location()).Format("2006-01-02 15:04")))
	} else {
		sb.WriteString(b.t.T("bot.last.not_delivered"))
	}
	sb.WriteString(driveLinks(parts))
	if receipt.Error != "" {
		sb.WriteString(b.t.T("bot.last.error", receipt.Error))
	}
	return strings.TrimRight(sb.String(), "\n")
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// setPeriod moves a pending receipt to a period and names its files after
// it. A single file is named after the template; the files of an album also
// carry their page number, so they do not overwrite each other in Drive.
func (b *Bot) setPeriod(pending *store.Pending, target period.Period) {
	pending.Period = target.String()

	base := target.Format(b.cfg.FilenameTemplate, b.cfg.Locale)
	for i := range pending.Files {
		extension := filepath.Ext(pending.Files[i].FileName)
		if len(pending.Files) == 1 {
			pending.Files[i].FileName = base + extension
			continue
		}
		pending.Files[i].FileName = fmt.Sprintf("%s (%d)%s", base, i+1, extension)
	}
}

// baseName renders the name the files of a period share, without extension
// or page number. Empty when the period does not parse.
func (b *Bot) baseName(rawPeriod string) string {
	parsed, err := period.Parse(rawPeriod)
	if err != nil {
		return ""
	}
	return parsed.Format(b.cfg.FilenameTemplate, b.cfg.Locale)
}

// filesLabel names the files of a receipt in a sentence: the file name when
// there is one, the shared name and the count when there are several.
func (b *Bot) filesLabel(rawPeriod string, names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	base := b.baseName(rawPeriod)
	if base == "" {
		return strings.Join(names, ", ")
	}
	return b.t.T("bot.file.set", base, len(names))
}

func fileNames(files []store.PendingFile) []string {
	names := make([]string, len(files))
	for i, file := range files {
		names[i] = file.FileName
	}
	return names
}

func partNames(parts []store.ReceiptFile) []string {
	names := make([]string, len(parts))
	for i, part := range parts {
		names[i] = part.FileName
	}
	return names
}

// allInDrive reports whether every file of a receipt can be read back.
func allInDrive(parts []store.ReceiptFile) bool {
	for _, part := range parts {
		if part.DriveFileID == "" {
			return false
		}
	}
	return len(parts) > 0
}

// driveLinks lists the Drive links of a receipt, one per line.
func driveLinks(parts []store.ReceiptFile) string {
	links := make([]string, 0, len(parts))
	for _, part := range parts {
		if part.DriveURL != "" {
			links = append(links, part.DriveURL)
		}
	}
	return strings.Join(links, "\n")
}

func archivedIDs(results []ArchiveResult) []string {
	ids := make([]string, len(results))
	for i, result := range results {
		ids[i] = result.FileID
	}
	return ids
}

// summarize fills the top level fields of a receipt from its files: the first
// file, which is what the panel and Home Assistant link to, and the combined
// size.
func summarize(receipt *store.Receipt) {
	if len(receipt.Files) == 0 {
		return
	}
	first := receipt.Files[0]
	receipt.FileName = first.FileName
	receipt.MIMEType = first.MIMEType
	receipt.DriveFileID = first.DriveFileID
	receipt.DriveURL = first.DriveURL
	receipt.Size = 0
	for _, file := range receipt.Files {
		receipt.Size += file.Size
	}
}

// captionFor renders the WhatsApp caption of a period: the one edited for the
// receipt when there is one, the configured one otherwise. Both may use the
// period placeholders.
func (b *Bot) captionFor(rawPeriod, override string) string {
	caption := b.cfg.WhatsAppCaption
	if override != "" {
		caption = override
	}
	parsed, err := period.Parse(rawPeriod)
	if err != nil {
		return caption
	}
	return parsed.Format(caption, b.cfg.Locale)
}

// promptText renders the confirmation message of a pending receipt.
func (b *Bot) promptText(pending store.Pending, warning lang.Ref) string {
	label, year := pending.Period, b.now().Year()
	if parsed, err := period.Parse(pending.Period); err == nil {
		label = parsed.Format("{MONTH} {YYYY}", b.cfg.Locale)
		year = parsed.Year
	}

	var sb strings.Builder
	sb.WriteString(b.t.T("bot.prompt.title", label))
	for i, file := range pending.Files {
		key := "bot.prompt.file"
		if i > 0 {
			key = "bot.file.more"
		}
		sb.WriteString(b.t.T(key, file.FileName, humanSize(b.t, file.Size)))
	}
	sb.WriteString(b.t.T("bot.prompt.drive", b.cfg.DriveFolderName, year))
	sb.WriteString(b.t.T("bot.prompt.whatsapp", b.cfg.WhatsAppRecipient))
	captionKey := "bot.prompt.caption"
	if pending.Caption != "" {
		captionKey = "bot.prompt.caption_edited"
	}
	sb.WriteString(b.t.T(captionKey, b.captionFor(pending.Period, pending.Caption)))
	if pending.RequestedBy != "" {
		sb.WriteString(b.t.T("bot.prompt.from", pending.RequestedBy))
	}

	if existing, ok := b.store.ReceiptFor(pending.Period); ok {
		sb.WriteString(b.t.T("bot.prompt.replaces",
			pending.Period, existing.ArchivedAt.In(b.cfg.Location()).Format("2006-01-02")))
	}
	if !warning.IsZero() {
		sb.WriteString(b.t.T("bot.prompt.warning", b.t.Render(warning)))
	}

	sb.WriteString(b.t.T("bot.prompt.confirm"))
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
func (b *Bot) stageLine(nameKey string, stage interface{ Available() bool }, fallback string) string {
	name := b.t.T(nameKey)
	if stage.Available() {
		return fmt.Sprintf("  %s %s\n", mark(true), name)
	}
	return fmt.Sprintf("  %s %s — %s\n", mark(false), name, b.t.Render(reasonFor(stage, fallback)))
}

// Compile time guard: the placeholder stages must satisfy their interfaces.
var (
	_ Archiver  = UnwiredArchiver{}
	_ Messenger = UnwiredMessenger{}
)
