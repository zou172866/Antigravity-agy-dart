package contexttools

import (
	"context"
	"sync"
	"time"

	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/store"
)

type dbSnapshotSink struct {
	ctx       context.Context
	db        *store.DB
	sessionID identity.SessionID
	worktree  string
}

func (s *dbSnapshotSink) SaveSnapshot(id, label, content string) error {
	if s == nil || s.db == nil || content == "" {
		return nil
	}
	err := s.db.Update(s.ctx, func(tx *store.Tx) error {
		_, iErr := tx.IndexContent(store.IndexInput{
			SourceID:  id,
			SessionID: s.sessionID,
			Worktree:  s.worktree,
			Agent:     "antigravity",
			Kind:      "execution-snapshot",
			Label:     label,
			Content:   content,
			Dedup:     false,
		})
		return iErr
	})
	if err == nil {
		_, _ = s.db.PruneExecutionSnapshots(s.ctx, 32)
	}
	return err
}

func (s *dbSnapshotSink) DiscardSnapshot(id string) error {
	if s == nil || s.db == nil || id == "" {
		return nil
	}
	return s.db.DeleteSourceByID(s.ctx, id)
}

type issuedInstructionEntry struct {
	src       handoff.UserInstructionSource
	convID    identity.ConvID
	expiresAt time.Time
}

type issuedInstructionCache struct {
	mu      sync.Mutex
	order   []string
	entries map[string]issuedInstructionEntry
}

func newIssuedInstructionCache() *issuedInstructionCache {
	return &issuedInstructionCache{
		entries: make(map[string]issuedInstructionEntry),
	}
}

func (c *issuedInstructionCache) Put(src handoff.UserInstructionSource, convID identity.ConvID, now time.Time) {
	if c == nil || src.SourceID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]issuedInstructionEntry)
	}
	if convID != "" {
		kept := c.order[:0]
		for _, k := range c.order {
			if k != src.SourceID {
				if ent, ok := c.entries[k]; ok && ent.convID == convID {
					delete(c.entries, k)
					continue
				}
			}
			kept = append(kept, k)
		}
		c.order = kept
	}
	if _, exists := c.entries[src.SourceID]; !exists {
		c.order = append(c.order, src.SourceID)
	}
	c.entries[src.SourceID] = issuedInstructionEntry{
		src:       src,
		convID:    convID,
		expiresAt: now.Add(10 * time.Minute),
	}
	for len(c.order) > 64 {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
}

func (c *issuedInstructionCache) Get(sourceID string, now time.Time) (issuedInstructionEntry, bool) {
	if c == nil || sourceID == "" {
		return issuedInstructionEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ent, ok := c.entries[sourceID]
	if !ok {
		return issuedInstructionEntry{}, false
	}
	if !ent.expiresAt.IsZero() && now.After(ent.expiresAt) {
		delete(c.entries, sourceID)
		return issuedInstructionEntry{}, false
	}
	return ent, true
}
