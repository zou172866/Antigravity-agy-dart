package contexttools

import (
	"sync"
	"time"

	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
)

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
