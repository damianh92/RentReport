package bot

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"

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
	Warning string
}

// errNoAttachment means the message carried nothing to archive.
var errNoAttachment = fmt.Errorf("message carries no photo or document")

// classify decides whether a message carries a receipt this add-on can handle.
//
// Photos are recompressed by Telegram and always arrive as JPEG. Files sent as
// documents keep their original bytes, which is the better way to send a
// receipt, and are the only way a PDF can arrive.
func classify(msg *telegram.Message) (source, error) {
	if photo := msg.LargestPhoto(); photo != nil {
		return source{
			FileID:   photo.FileID,
			MIMEType: "image/jpeg",
			Size:     photo.FileSize,
			Kind:     KindImage,
		}, nil
	}

	doc := msg.Document
	if doc == nil {
		return source{}, errNoAttachment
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
		s.Warning = "This is a HEIC file. It will be archived as is, but WhatsApp may not preview it. Sending it as a normal photo avoids that."
	case strings.HasPrefix(mime, "image/"):
		s.Kind = KindImage
	default:
		return source{}, fmt.Errorf("unsupported file type %q", mime)
	}

	return s, nil
}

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
func humanSize(n int64) string {
	switch {
	case n <= 0:
		return "unknown size"
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

// commandMenu is published to Telegram clients as the bot command list.
func commandMenu() []telegram.BotCommand {
	return []telegram.BotCommand{
		{Command: "status", Description: "Show setup and pipeline status"},
		{Command: "last", Description: "Show the most recent archived receipt"},
		{Command: "period", Description: "Set the period of the pending receipt, e.g. /period 2026-09"},
		{Command: "cancel", Description: "Discard the pending receipt"},
		{Command: "resend", Description: "Send the last archived receipt again"},
		{Command: "link", Description: "Link or re-link the WhatsApp session"},
		{Command: "help", Description: "Show what this bot does"},
	}
}

const helpText = `RentReport archives your rent receipts and forwards them to your landlord.

Send a photo, an image file or a PDF to this group and I will ask you to
confirm the rent period before anything leaves the device. Sending the receipt
as a file instead of a photo keeps the original quality.

Commands:
/status  setup and pipeline status
/last    most recent archived receipt
/period  set the period of the pending receipt, e.g. /period 2026-09
/cancel  discard the pending receipt
/resend  send the last archived receipt again
/link    link or re-link the WhatsApp session`

// keyboardFor builds the confirmation buttons for a pending receipt.
func keyboardFor(id string) *telegram.InlineKeyboardMarkup {
	return &telegram.InlineKeyboardMarkup{
		InlineKeyboard: [][]telegram.InlineKeyboardButton{
			{
				{Text: "◀ Previous month", CallbackData: "sh:" + id + ":-1"},
				{Text: "Next month ▶", CallbackData: "sh:" + id + ":1"},
			},
			{
				{Text: "✅ Confirm", CallbackData: "ok:" + id},
				{Text: "✖ Cancel", CallbackData: "no:" + id},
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
