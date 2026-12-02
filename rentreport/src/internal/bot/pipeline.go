package bot

import (
	"context"
	"errors"

	"rentreport/internal/lang"
)

// Kind is the sort of file a receipt is, which decides how it is delivered
// over WhatsApp: images get a preview, PDFs are sent as documents.
type Kind string

const (
	// KindImage is a photo or an image file.
	KindImage Kind = "image"
	// KindPDF is a PDF document.
	KindPDF Kind = "pdf"
)

// Attachment is a downloaded receipt ready to be archived and delivered.
type Attachment struct {
	Kind     Kind
	FileName string
	MIMEType string
	Data     []byte
}

// ArchiveSet is everything one receipt archives: one file, or one per page of
// an album.
type ArchiveSet struct {
	// Period is the rent period, as YYYY-MM.
	Period string
	// BaseName is the file name the receipt's files share, without extension
	// or page number. Earlier files of the period that start with it and are
	// not part of this set are superseded.
	BaseName    string
	Attachments []Attachment
}

// ArchiveResult identifies a receipt file stored in Google Drive.
type ArchiveResult struct {
	FileID string
	URL    string
}

// Archiver stores a receipt in Google Drive.
type Archiver interface {
	// Available reports whether the archiver can run right now.
	Available() bool
	// Archive uploads the attachments of a receipt and returns one result per
	// attachment, in the same order.
	Archive(ctx context.Context, set ArchiveSet) ([]ArchiveResult, error)
}

// Messenger forwards a receipt over WhatsApp.
type Messenger interface {
	// Available reports whether the WhatsApp session is linked and usable.
	Available() bool
	// Send delivers the attachment to the recipient with the given caption.
	Send(ctx context.Context, recipient, caption string, attachment Attachment) error
}

// Reasoner is implemented by pipeline stages that can explain why they are
// unavailable. The explanation is shown to the user in Telegram, so it has to
// say what to do about it — and it travels as a deferred message, since the
// stage does not know the language.
type Reasoner interface {
	Reason() lang.Ref
}

// reasonFor asks a stage why it cannot run, falling back to a generic line.
func reasonFor(stage any, fallback string) lang.Ref {
	if reasoner, ok := stage.(Reasoner); ok {
		if reason := reasoner.Reason(); !reason.IsZero() {
			return reason
		}
	}
	return lang.Msg(fallback)
}

// Fetcher is implemented by an Archiver that can read a receipt back out of
// the archive, which is what /resend needs: the bytes are not kept anywhere
// once the pipeline is done with them.
type Fetcher interface {
	Fetch(ctx context.Context, fileID string) ([]byte, error)
}

// Linker is implemented by a Messenger whose session the user has to set up,
// so /link can start it.
type Linker interface {
	Link() error
}

// ErrNotWired is returned by the placeholders that stand in for a stage the
// caller did not supply.
var ErrNotWired = errors.New("not wired up yet")

// UnwiredArchiver stands in when no archiver was supplied.
type UnwiredArchiver struct{}

// Available always reports false.
func (UnwiredArchiver) Available() bool { return false }

// Reason explains the placeholder.
func (UnwiredArchiver) Reason() lang.Ref { return lang.Msg("stage.drive.unwired") }

// Archive always fails with ErrNotWired.
func (UnwiredArchiver) Archive(context.Context, ArchiveSet) ([]ArchiveResult, error) {
	return nil, ErrNotWired
}

// UnwiredMessenger stands in when no messenger was supplied.
type UnwiredMessenger struct{}

// Available always reports false.
func (UnwiredMessenger) Available() bool { return false }

// Reason explains the placeholder.
func (UnwiredMessenger) Reason() lang.Ref { return lang.Msg("stage.whatsapp.unwired") }

// Send always fails with ErrNotWired.
func (UnwiredMessenger) Send(context.Context, string, string, Attachment) error {
	return ErrNotWired
}
