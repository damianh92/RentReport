// Package store persists the add-on state to /data so that pending
// confirmations and the receipt history survive restarts and updates.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// maxReceipts caps the history. Rent produces about twelve entries a year, so
// this keeps many years while bounding the file size.
const maxReceipts = 500

// Status describes how far a receipt got through the pipeline.
type Status string

const (
	// StatusArchived means the file reached Google Drive but was not
	// delivered over WhatsApp.
	StatusArchived Status = "archived"
	// StatusDelivered means the whole pipeline succeeded.
	StatusDelivered Status = "delivered"
	// StatusFailed means the receipt never reached Drive.
	StatusFailed Status = "failed"
)

// Pending is a receipt waiting for the user to confirm it in Telegram. A
// receipt sent as an album carries one file per photo.
type Pending struct {
	ID          string        `json:"id"`
	ChatID      int64         `json:"chat_id"`
	SourceMsgID int64         `json:"source_message_id"`
	PromptMsgID int64         `json:"prompt_message_id"`
	Files       []PendingFile `json:"files"`
	Period      string        `json:"period"`
	RequestedBy string        `json:"requested_by"`
	CreatedAt   time.Time     `json:"created_at"`
	// Caption replaces the configured WhatsApp caption for this receipt
	// only. Empty means the configured one.
	Caption string `json:"caption,omitempty"`
	// CaptionAskMsgID is the message asking for a new caption, while the bot
	// waits for the answer. Zero when it is not waiting.
	CaptionAskMsgID int64 `json:"caption_ask_message_id,omitempty"`
}

// PendingFile is one file of a pending receipt, still on Telegram.
type PendingFile struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MIMEType string `json:"mime_type"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
}

// Size is the combined size of the files.
func (p Pending) Size() int64 {
	var total int64
	for _, file := range p.Files {
		total += file.Size
	}
	return total
}

// UnmarshalJSON also reads a confirmation stored before receipts could hold
// several files, so one left open across an update can still be confirmed.
func (p *Pending) UnmarshalJSON(data []byte) error {
	type plain Pending
	var decoded struct {
		plain
		PendingFile
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*p = Pending(decoded.plain)
	if len(p.Files) == 0 && decoded.FileID != "" {
		p.Files = []PendingFile{decoded.PendingFile}
	}
	return nil
}

// Receipt is one archived rent receipt. The top level fields describe its
// first file, which is what the panel and Home Assistant link to; Files lists
// all of them.
type Receipt struct {
	Period      string        `json:"period"`
	FileName    string        `json:"file_name"`
	MIMEType    string        `json:"mime_type"`
	Size        int64         `json:"size"`
	DriveFileID string        `json:"drive_file_id,omitempty"`
	DriveURL    string        `json:"drive_url,omitempty"`
	Files       []ReceiptFile `json:"files,omitempty"`
	// Caption is the caption the receipt was sent with when it was edited
	// for this receipt, so a resend says the same. Empty means the
	// configured one.
	Caption     string     `json:"caption,omitempty"`
	ArchivedAt  time.Time  `json:"archived_at"`
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
	Status      Status     `json:"status"`
	Error       string     `json:"error,omitempty"`
}

// ReceiptFile is one archived file of a receipt.
type ReceiptFile struct {
	FileName    string `json:"file_name"`
	MIMEType    string `json:"mime_type"`
	Size        int64  `json:"size"`
	DriveFileID string `json:"drive_file_id,omitempty"`
	DriveURL    string `json:"drive_url,omitempty"`
}

// Parts returns the files of the receipt. A receipt recorded before receipts
// could hold several files has only the top level fields.
func (r Receipt) Parts() []ReceiptFile {
	if len(r.Files) > 0 {
		return r.Files
	}
	return []ReceiptFile{{
		FileName:    r.FileName,
		MIMEType:    r.MIMEType,
		Size:        r.Size,
		DriveFileID: r.DriveFileID,
		DriveURL:    r.DriveURL,
	}}
}

type state struct {
	// UpdateOffset is the next Telegram update ID to request. Persisting it
	// means a restart resumes exactly where polling stopped instead of
	// replaying or dropping messages.
	UpdateOffset int64              `json:"update_offset"`
	Pending      map[string]Pending `json:"pending"`
	Receipts     []Receipt          `json:"receipts"`
	// DriveFolders maps a folder path to the Drive ID that was created for
	// it. Remembering the ID means the add-on keeps writing to the same
	// folder even after it is moved or renamed in the Drive web UI.
	DriveFolders map[string]string `json:"drive_folders,omitempty"`
}

// Store is a small JSON backed state file guarded by a mutex.
type Store struct {
	path  string
	mu    sync.Mutex
	state state
}

// Open loads the state file, creating an empty one when it does not exist.
func Open(path string) (*Store, error) {
	s := &Store{
		path:  path,
		state: state{Pending: map[string]Pending{}, DriveFolders: map[string]string{}},
	}

	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, fmt.Errorf("reading state file: %w", err)
	}

	if err := json.Unmarshal(data, &s.state); err != nil {
		return nil, fmt.Errorf("parsing state file: %w", err)
	}
	if s.state.Pending == nil {
		s.state.Pending = map[string]Pending{}
	}
	if s.state.DriveFolders == nil {
		s.state.DriveFolders = map[string]string{}
	}
	return s, nil
}

// save writes the state atomically so a crash mid-write cannot truncate it.
// The caller must hold the mutex.
func (s *Store) save() error {
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding state: %w", err)
	}

	dir := filepath.Dir(s.path)
	temp, err := os.CreateTemp(dir, ".state-*.json")
	if err != nil {
		return fmt.Errorf("creating temporary state file: %w", err)
	}
	tempName := temp.Name()

	if _, err := temp.Write(data); err != nil {
		temp.Close()
		os.Remove(tempName)
		return fmt.Errorf("writing temporary state file: %w", err)
	}
	if err := temp.Close(); err != nil {
		os.Remove(tempName)
		return fmt.Errorf("closing temporary state file: %w", err)
	}
	if err := os.Rename(tempName, s.path); err != nil {
		os.Remove(tempName)
		return fmt.Errorf("replacing state file: %w", err)
	}
	return nil
}

// PutPending stores or replaces a pending confirmation.
func (s *Store) PutPending(p Pending) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.state.Pending[p.ID] = p
	return s.save()
}

// Pending returns a pending confirmation by ID.
func (s *Store) Pending(id string) (Pending, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p, ok := s.state.Pending[id]
	return p, ok
}

// LatestPending returns the most recent pending confirmation of a chat, which
// is what a bare command such as /period applies to.
func (s *Store) LatestPending(chatID int64) (Pending, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var latest Pending
	found := false
	for _, p := range s.state.Pending {
		if p.ChatID != chatID {
			continue
		}
		if !found || p.CreatedAt.After(latest.CreatedAt) {
			latest, found = p, true
		}
	}
	return latest, found
}

// PendingAnswering returns the pending confirmation a text message in a chat
// is for: the one whose prompt or caption request it replies to, or, for a
// message that replies to nothing, the latest one waiting for a caption.
func (s *Store) PendingAnswering(chatID, replyTo int64) (Pending, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var latest Pending
	found := false
	for _, p := range s.state.Pending {
		if p.ChatID != chatID {
			continue
		}
		if replyTo != 0 {
			if replyTo == p.PromptMsgID || replyTo == p.CaptionAskMsgID {
				return p, true
			}
			continue
		}
		if p.CaptionAskMsgID == 0 {
			continue
		}
		if !found || p.CreatedAt.After(latest.CreatedAt) {
			latest, found = p, true
		}
	}
	return latest, found
}

// DeletePending removes a pending confirmation.
func (s *Store) DeletePending(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.state.Pending[id]; !ok {
		return nil
	}
	delete(s.state.Pending, id)
	return s.save()
}

// PrunePending drops confirmations older than maxAge and reports how many were
// removed. Telegram buttons of an abandoned prompt would otherwise linger
// forever.
func (s *Store) PrunePending(maxAge time.Duration, now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	removed := 0
	for id, p := range s.state.Pending {
		if now.Sub(p.CreatedAt) > maxAge {
			delete(s.state.Pending, id)
			removed++
		}
	}
	if removed == 0 {
		return 0, nil
	}
	return removed, s.save()
}

// PendingCount returns how many confirmations are open.
func (s *Store) PendingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.state.Pending)
}

// AddReceipt appends a receipt to the history, replacing any previous entry
// for the same period.
func (s *Store) AddReceipt(r Receipt) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	replaced := false
	for i := range s.state.Receipts {
		if s.state.Receipts[i].Period == r.Period {
			s.state.Receipts[i] = r
			replaced = true
			break
		}
	}
	if !replaced {
		s.state.Receipts = append(s.state.Receipts, r)
	}

	sort.Slice(s.state.Receipts, func(i, j int) bool {
		return s.state.Receipts[i].Period > s.state.Receipts[j].Period
	})
	if len(s.state.Receipts) > maxReceipts {
		s.state.Receipts = s.state.Receipts[:maxReceipts]
	}
	return s.save()
}

// Receipts returns the history, most recent period first.
func (s *Store) Receipts() []Receipt {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]Receipt, len(s.state.Receipts))
	copy(out, s.state.Receipts)
	return out
}

// ReceiptFor returns the receipt already archived for a period, if any.
func (s *Store) ReceiptFor(period string) (Receipt, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, r := range s.state.Receipts {
		if r.Period == period {
			return r, true
		}
	}
	return Receipt{}, false
}

// LatestReceipt returns the most recent receipt by period.
func (s *Store) LatestReceipt() (Receipt, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.state.Receipts) == 0 {
		return Receipt{}, false
	}
	return s.state.Receipts[0], true
}

// FolderID returns the Drive folder remembered for a path.
func (s *Store) FolderID(path string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id, ok := s.state.DriveFolders[path]
	return id, ok
}

// RememberFolder records the Drive folder created for a path.
func (s *Store) RememberFolder(path, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state.DriveFolders == nil {
		s.state.DriveFolders = map[string]string{}
	}
	if s.state.DriveFolders[path] == id {
		return nil
	}
	s.state.DriveFolders[path] = id
	return s.save()
}

// ForgetFolders drops every remembered Drive folder, which is what a change of
// Google account calls for.
func (s *Store) ForgetFolders() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.state.DriveFolders) == 0 {
		return nil
	}
	s.state.DriveFolders = map[string]string{}
	return s.save()
}

// UpdateOffset returns the next Telegram update ID to request. Zero means the
// add-on has never polled, in which case the caller should skip the backlog.
func (s *Store) UpdateOffset() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.state.UpdateOffset
}

// SetUpdateOffset records how far polling got.
func (s *Store) SetUpdateOffset(offset int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if offset <= s.state.UpdateOffset {
		return nil
	}
	s.state.UpdateOffset = offset
	return s.save()
}
