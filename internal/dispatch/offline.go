package dispatch

import (
	"sort"
	"sync"
	"time"
)

// EntryType identifies the kind of buffered offline record.
type EntryType string

const (
	EntryTypeCheckIn EntryType = "checkin"
	EntryTypeEvent   EntryType = "event"
)

// EntryStatus tracks where an offline entry is in the replay lifecycle.
type EntryStatus string

const (
	EntryStatusPending EntryStatus = "pending"
	EntryStatusSynced  EntryStatus = "synced"
	EntryStatusFailed  EntryStatus = "failed"
)

// OfflineEntry is a buffered check-in or event report captured while the
// patrol terminal was offline. The ID field is the idempotency key.
type OfflineEntry struct {
	ID        string
	Type      EntryType
	Timestamp time.Time
	Payload   []byte
	Status    EntryStatus
}

// OfflineBuffer stores offline check-ins and events until network recovery,
// then replays them in timestamp order. It deduplicates by entry ID and routes
// entries that fail application to a manual-review queue.
type OfflineBuffer struct {
	mu           sync.Mutex
	entries      map[string]*OfflineEntry
	pendingOrder []string // IDs of pending entries, kept for stable iteration
	manualReview []*OfflineEntry
}

// NewOfflineBuffer creates an empty buffer.
func NewOfflineBuffer() *OfflineBuffer {
	return &OfflineBuffer{
		entries: make(map[string]*OfflineEntry),
	}
}

// AddBatch appends multiple entries. Duplicate IDs (by client ID) are skipped
// so a retransmission cannot create duplicate records. Returns the number newly
// accepted.
func (b *OfflineBuffer) AddBatch(entries []OfflineEntry) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	added := 0
	for i := range entries {
		e := entries[i]
		if e.ID == "" {
			continue
		}
		if _, exists := b.entries[e.ID]; exists {
			continue // idempotent: already buffered
		}
		e.Status = EntryStatusPending
		b.entries[e.ID] = &e
		b.pendingOrder = append(b.pendingOrder, e.ID)
		added++
	}
	return added
}

// Sync replays all pending entries in timestamp order. The apply callback
// receives each entry; a nil error marks it synced, a non-nil error moves it
// to the manual-review queue. Returns counts.
func (b *OfflineBuffer) Sync(apply func(*OfflineEntry) error) SyncResult {
	b.mu.Lock()
	pending := make([]*OfflineEntry, 0, len(b.pendingOrder))
	for _, id := range b.pendingOrder {
		if e := b.entries[id]; e != nil && e.Status == EntryStatusPending {
			pending = append(pending, e)
		}
	}
	b.mu.Unlock()

	// Sort by timestamp so replay preserves the original chronological order.
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].Timestamp.Before(pending[j].Timestamp)
	})

	var result SyncResult
	for _, e := range pending {
		err := apply(e)
		b.mu.Lock()
		if err != nil {
			e.Status = EntryStatusFailed
			b.manualReview = append(b.manualReview, e)
			result.Failed++
		} else {
			e.Status = EntryStatusSynced
			result.Synced++
		}
		b.mu.Unlock()
	}
	return result
}

// ListManualReview returns entries that failed automatic replay.
func (b *OfflineBuffer) ListManualReview() []*OfflineEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*OfflineEntry, len(b.manualReview))
	copy(out, b.manualReview)
	return out
}

// ResolveManualReview removes an entry from the manual-review queue.
func (b *OfflineBuffer) ResolveManualReview(entryID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, e := range b.manualReview {
		if e.ID == entryID {
			b.manualReview = append(b.manualReview[:i], b.manualReview[i+1:]...)
			return nil
		}
	}
	return ErrNotFound
}

// PendingCount returns the number of entries awaiting replay.
func (b *OfflineBuffer) PendingCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, id := range b.pendingOrder {
		if e := b.entries[id]; e != nil && e.Status == EntryStatusPending {
			n++
		}
	}
	return n
}
