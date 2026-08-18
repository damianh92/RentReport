package bot

import (
	"context"
	"errors"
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

// ArchiveResult identifies a receipt stored in Google Drive.
type ArchiveResult struct {
	FileID string
	URL    string
}

// Archiver stores a receipt in Google Drive. Implemented in a later milestone.
type Archiver interface {
	// Available reports whether the archiver can run right now.
	Available() bool
	// Archive uploads the attachment under the given rent period.
	Archive(ctx context.Context, period string, attachment Attachment) (ArchiveResult, error)
}

// Messenger forwards a receipt over WhatsApp. Implemented in a later
// milestone.
type Messenger interface {
	// Available reports whether the WhatsApp session is linked and usable.
	Available() bool
	// Send delivers the attachment to the recipient with the given caption.
	Send(ctx context.Context, recipient, caption string, attachment Attachment) error
}

// Reasoner is implemented by pipeline stages that can explain why they are
// unavailable. The explanation is shown to the user in Telegram, so it has to
// say what to do about it.
type Reasoner interface {
	Reason() string
}

// reasonFor asks a stage why it cannot run, falling back to a generic line.
func reasonFor(stage any, fallback string) string {
	if reasoner, ok := stage.(Reasoner); ok {
		if reason := reasoner.Reason(); reason != "" {
			return reason
		}
	}
	return fallback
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

// ErrNotWired is returned by the placeholder implementations that stand in for
// milestones that are not built yet.
var ErrNotWired = errors.New("not wired up yet")

// UnwiredArchiver is the placeholder used until Google Drive is implemented.
type UnwiredArchiver struct{}

// Available always reports false.
func (UnwiredArchiver) Available() bool { return false }

// Reason explains the placeholder.
func (UnwiredArchiver) Reason() string { return "Google Drive archiving is not wired up yet." }

// Archive always fails with ErrNotWired.
func (UnwiredArchiver) Archive(context.Context, string, Attachment) (ArchiveResult, error) {
	return ArchiveResult{}, ErrNotWired
}

// UnwiredMessenger is the placeholder used until WhatsApp is implemented.
type UnwiredMessenger struct{}

// Available always reports false.
func (UnwiredMessenger) Available() bool { return false }

// Reason explains the placeholder.
func (UnwiredMessenger) Reason() string { return "WhatsApp delivery is not wired up yet." }

// Send always fails with ErrNotWired.
func (UnwiredMessenger) Send(context.Context, string, string, Attachment) error {
	return ErrNotWired
}
