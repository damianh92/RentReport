package store

import (
	"path/filepath"
	"testing"
	"time"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("opening store: %v", err)
	}
	return s, path
}

func TestOpenMissingFile(t *testing.T) {
	s, _ := newStore(t)

	if s.PendingCount() != 0 || len(s.Receipts()) != 0 || s.UpdateOffset() != 0 {
		t.Error("a fresh store should be empty")
	}
}

func TestPendingRoundTripsThroughDisk(t *testing.T) {
	s, path := newStore(t)

	pending := Pending{
		ID:        "abc123",
		ChatID:    -100,
		FileID:    "file-1",
		FileName:  "2026-09 - Rent.pdf",
		Period:    "2026-09",
		CreatedAt: time.Now().UTC().Truncate(time.Second),
	}
	if err := s.PutPending(pending); err != nil {
		t.Fatalf("storing pending: %v", err)
	}

	// A restart must not lose the confirmation, otherwise the buttons of a
	// prompt sent before an add-on update stop working.
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopening store: %v", err)
	}

	got, found := reopened.Pending("abc123")
	if !found {
		t.Fatal("pending confirmation did not survive a reopen")
	}
	if got.Period != "2026-09" || got.FileName != pending.FileName {
		t.Errorf("pending = %+v, want %+v", got, pending)
	}
}

func TestLatestPendingPerChat(t *testing.T) {
	s, _ := newStore(t)

	base := time.Now().UTC()
	mustPut(t, s, Pending{ID: "old", ChatID: 1, CreatedAt: base.Add(-time.Hour)})
	mustPut(t, s, Pending{ID: "new", ChatID: 1, CreatedAt: base})
	mustPut(t, s, Pending{ID: "other", ChatID: 2, CreatedAt: base.Add(time.Hour)})

	got, found := s.LatestPending(1)
	if !found || got.ID != "new" {
		t.Errorf("LatestPending(1) = %+v, want the newest entry of chat 1", got)
	}

	if _, found := s.LatestPending(3); found {
		t.Error("LatestPending should report nothing for an unknown chat")
	}
}

func TestPrunePending(t *testing.T) {
	s, _ := newStore(t)

	now := time.Now().UTC()
	mustPut(t, s, Pending{ID: "stale", ChatID: 1, CreatedAt: now.Add(-48 * time.Hour)})
	mustPut(t, s, Pending{ID: "fresh", ChatID: 1, CreatedAt: now.Add(-time.Hour)})

	removed, err := s.PrunePending(24*time.Hour, now)
	if err != nil {
		t.Fatalf("pruning: %v", err)
	}
	if removed != 1 {
		t.Errorf("removed %d entries, want 1", removed)
	}
	if _, found := s.Pending("fresh"); !found {
		t.Error("a fresh confirmation must survive pruning")
	}
}

// TestAddReceiptReplacesPeriod covers re-uploading a receipt for a month that
// was already archived: the history must hold one entry per period.
func TestAddReceiptReplacesPeriod(t *testing.T) {
	s, _ := newStore(t)

	first := Receipt{Period: "2026-09", FileName: "a.pdf", ArchivedAt: time.Now(), Status: StatusArchived}
	second := Receipt{Period: "2026-09", FileName: "b.pdf", ArchivedAt: time.Now(), Status: StatusDelivered}

	if err := s.AddReceipt(first); err != nil {
		t.Fatalf("adding receipt: %v", err)
	}
	if err := s.AddReceipt(second); err != nil {
		t.Fatalf("adding receipt: %v", err)
	}

	receipts := s.Receipts()
	if len(receipts) != 1 {
		t.Fatalf("history holds %d entries, want 1", len(receipts))
	}
	if receipts[0].FileName != "b.pdf" || receipts[0].Status != StatusDelivered {
		t.Errorf("receipt = %+v, want the replacement", receipts[0])
	}
}

func TestReceiptsAreSortedNewestFirst(t *testing.T) {
	s, _ := newStore(t)

	for _, period := range []string{"2026-07", "2026-09", "2026-08", "2025-12"} {
		mustAdd(t, s, Receipt{Period: period, ArchivedAt: time.Now(), Status: StatusDelivered})
	}

	receipts := s.Receipts()
	want := []string{"2026-09", "2026-08", "2026-07", "2025-12"}
	for i, period := range want {
		if receipts[i].Period != period {
			t.Errorf("receipts[%d] = %s, want %s", i, receipts[i].Period, period)
		}
	}

	latest, found := s.LatestReceipt()
	if !found || latest.Period != "2026-09" {
		t.Errorf("LatestReceipt = %+v, want 2026-09", latest)
	}
}

func TestReceiptsIsACopy(t *testing.T) {
	s, _ := newStore(t)
	mustAdd(t, s, Receipt{Period: "2026-09", FileName: "original.pdf", ArchivedAt: time.Now()})

	snapshot := s.Receipts()
	snapshot[0].FileName = "mutated.pdf"

	if again := s.Receipts(); again[0].FileName != "original.pdf" {
		t.Error("Receipts must return a copy, the caller mutated the store")
	}
}

func TestUpdateOffsetOnlyMovesForward(t *testing.T) {
	s, path := newStore(t)

	if err := s.SetUpdateOffset(10); err != nil {
		t.Fatalf("setting offset: %v", err)
	}
	// Updates are handled in order, but a retry must never rewind the offset
	// and replay a receipt.
	if err := s.SetUpdateOffset(5); err != nil {
		t.Fatalf("setting offset: %v", err)
	}
	if s.UpdateOffset() != 10 {
		t.Errorf("offset = %d, want 10", s.UpdateOffset())
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopening store: %v", err)
	}
	if reopened.UpdateOffset() != 10 {
		t.Errorf("offset after reopen = %d, want 10", reopened.UpdateOffset())
	}
}

func mustPut(t *testing.T, s *Store, p Pending) {
	t.Helper()

	if err := s.PutPending(p); err != nil {
		t.Fatalf("storing pending: %v", err)
	}
}

func mustAdd(t *testing.T, s *Store, r Receipt) {
	t.Helper()

	if err := s.AddReceipt(r); err != nil {
		t.Fatalf("adding receipt: %v", err)
	}
}
