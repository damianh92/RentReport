package bot

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"rentreport/internal/lang"
	"rentreport/internal/store"
	"rentreport/internal/telegram"
)

// source is an attachment as it arrived from Telegram, before it is renamed
// according to the rent period.
type source struct {
	FileID   string
	FileName string
	MIMEType string
	Size     int64
	Kind     Kind
	// Warning is a non blocking remark shown to the user, for example when a
	// format survives archiving but previews badly on WhatsApp.
	Warning lang.Ref
}

// errNoAttachment means the message carried nothing to archive. It is never
// shown: a message with no file in it is simply not for us.
var errNoAttachment = errors.New("message carries no photo or document")

// classify decides whether a message carries a receipt this add-on can handle.
// A rejection comes back as a message to send rather than as an error, since
// it is written for the user and not for the log.
//
// Photos are recompressed by Telegram and always arrive as JPEG. Files sent as
// documents keep their original bytes, which is the better way to send a
// receipt, and are the only way a PDF can arrive.
func classify(msg *telegram.Message) (source, lang.Ref, error) {
	if photo := msg.LargestPhoto(); photo != nil {
		return source{
			FileID:   photo.FileID,
			MIMEType: "image/jpeg",
			Size:     photo.FileSize,
			Kind:     KindImage,
		}, lang.Ref{}, nil
	}

	doc := msg.Document
	if doc == nil {
		return source{}, lang.Ref{}, errNoAttachment
	}

	mime := strings.ToLower(strings.TrimSpace(doc.MimeType))
	if mime == "" {
		mime = mimeFromName(doc.FileName)
	}

	s := source{
		FileID:   doc.FileID,
		FileName: doc.FileName,
		MIMEType: mime,
		Size:     doc.FileSize,
	}

	switch {
	case mime == "application/pdf":
		s.Kind = KindPDF
	case mime == "image/heic" || mime == "image/heif":
		s.Kind = KindImage
		// iPhone sends HEIC when a photo is attached as a file. Drive keeps it
		// happily, WhatsApp does not preview it.
		s.Warning = lang.Msg("bot.file.heic")
	case strings.HasPrefix(mime, "image/"):
		s.Kind = KindImage
	default:
		return source{}, lang.Msg("bot.file.unsupported", mime), errUnsupported
	}

	return s, lang.Ref{}, nil
}

// errUnsupported means the file is not one the add-on can archive. The Ref
// returned alongside it is what the user reads.
var errUnsupported = errors.New("unsupported file type")

// mimeFromName guesses a type for clients that omit it.
func mimeFromName(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf":
		return "application/pdf"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".heic":
		return "image/heic"
	case ".heif":
		return "image/heif"
	default:
		return "application/octet-stream"
	}
}

// extensionFor picks the extension of the archived file, preferring the one
// the sender used.
func extensionFor(s source) string {
	if ext := strings.ToLower(filepath.Ext(s.FileName)); ext != "" {
		return ext
	}
	switch s.MIMEType {
	case "application/pdf":
		return ".pdf"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/heic":
		return ".heic"
	case "image/heif":
		return ".heif"
	default:
		return ".jpg"
	}
}

// newID returns a short identifier for a pending confirmation. Callback data
// is capped at 64 bytes by the Bot API, so it has to stay small.
func newID() string {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand does not fail in practice; a fixed prefix keeps the
		// flow working rather than dropping the receipt.
		return "fallback"
	}
	return hex.EncodeToString(buf)
}

// humanSize renders a byte count for humans.
func humanSize(t *lang.Catalog, n int64) string {
	switch {
	case n <= 0:
		return t.T("bot.file.unknown_size")
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

// commandMenu is published to Telegram clients as the bot command list. Only
// the configured language is registered, so the menu stays short; the bot
// itself answers the command names of every language it speaks.
func commandMenu(t *lang.Catalog) []telegram.BotCommand {
	commands := t.Commands()

	menu := make([]telegram.BotCommand, 0, len(commands))
	for _, command := range commands {
		menu = append(menu, telegram.BotCommand{
			Command:     command.Name,
			Description: command.Description,
		})
	}
	return menu
}

// keyboardFor builds the confirmation buttons for a pending receipt. The
// callback data is an internal identifier and stays the same in every
// language, so a prompt sent before the option changed still works.
func keyboardFor(t *lang.Catalog, pending store.Pending) *telegram.InlineKeyboardMarkup {
	id := pending.ID

	caption := []telegram.InlineKeyboardButton{
		{Text: t.T("bot.button.edit_caption"), CallbackData: "tx:" + id},
	}
	if pending.Caption != "" {
		caption = append(caption, telegram.InlineKeyboardButton{
			Text: t.T("bot.button.reset_caption"), CallbackData: "tr:" + id,
		})
	}

	return &telegram.InlineKeyboardMarkup{
		InlineKeyboard: [][]telegram.InlineKeyboardButton{
			{
				{Text: t.T("bot.button.previous"), CallbackData: "sh:" + id + ":-1"},
				{Text: t.T("bot.button.next"), CallbackData: "sh:" + id + ":1"},
			},
			caption,
			{
				{Text: t.T("bot.button.confirm"), CallbackData: "ok:" + id},
				{Text: t.T("bot.button.cancel"), CallbackData: "no:" + id},
			},
		},
	}
}

// parseCallback splits inline keyboard callback data into its action, the
// pending confirmation ID and an optional argument.
func parseCallback(data string) (action, id, arg string, ok bool) {
	parts := strings.Split(data, ":")
	if len(parts) < 2 {
		return "", "", "", false
	}
	if len(parts) > 2 {
		arg = parts[2]
	}
	return parts[0], parts[1], arg, true
}
