package fasttools

import (
	"container/list"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

const (
	defaultCallBudget   = 170 * time.Second
	defaultCallBudgetS  = 170
	defaultInlineCap    = utf8cap.MaxWireBytes
	defaultSearchTTLMs  = 15_000
	maxSearchCacheItems = 32
)

type Deps struct {
	Config    *config.Provider
	Pool      *index.Pool
	Workspace *workspace.Resolver
	Store     func() (*store.DB, error)
	Cache     *SearchCache
	Budget    time.Duration
}

func Tools(d Deps) []mcp.Tool {
	if d.Cache == nil {
		d.Cache = NewSearchCache()
	}
	if d.Budget <= 0 {
		d.Budget = defaultCallBudget
	}
	if d.Workspace == nil {
		d.Workspace = workspace.NewResolver(d.Config, nil)
	}
	return []mcp.Tool{
		newBatchSearchTool(d),
		newApplyEditsTool(d),
		newReadSlicesTool(d),
		newRunChecksTool(d),
	}
}

type trackedFileStat struct {
	absPath string
	mtimeNs int64
	size    int64
}

type searchCacheEntry struct {
	key       string
	createdAt time.Time
	text      string
	rawBytes  int
	tracked   []trackedFileStat
}

type SearchCache struct {
	mu    sync.Mutex
	epoch uint64
	order *list.List
	items map[string]*list.Element
}

func NewSearchCache() *SearchCache {
	return &SearchCache{
		order: list.New(),
		items: make(map[string]*list.Element),
	}
}

func (c *SearchCache) Epoch() uint64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	ep := c.epoch
	c.mu.Unlock()
	return ep
}

func (c *SearchCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.epoch++
	c.order.Init()
	c.items = make(map[string]*list.Element)
	c.mu.Unlock()
}

func (c *SearchCache) Get(key string, ttl time.Duration) (string, int, bool) {
	if c == nil || ttl <= 0 {
		return "", 0, false
	}
	c.mu.Lock()
	el, ok := c.items[key]
	if !ok {
		c.mu.Unlock()
		return "", 0, false
	}
	ent := el.Value.(*searchCacheEntry)
	if time.Since(ent.createdAt) > ttl {
		c.order.Remove(el)
		delete(c.items, key)
		c.mu.Unlock()
		return "", 0, false
	}
	tracked := append([]trackedFileStat(nil), ent.tracked...)
	text := ent.text
	rawBytes := ent.rawBytes
	c.order.MoveToBack(el)
	c.mu.Unlock()

	for _, tf := range tracked {
		st, err := os.Stat(tf.absPath)
		if err != nil || st.ModTime().UnixNano() != tf.mtimeNs || st.Size() != tf.size {
			c.Delete(key)
			return "", 0, false
		}
	}
	return text, rawBytes, true
}

func (c *SearchCache) Delete(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if el, ok := c.items[key]; ok {
		c.order.Remove(el)
		delete(c.items, key)
	}
	c.mu.Unlock()
}

func (c *SearchCache) Put(key, text string, rawBytes int, tracked []trackedFileStat) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(key, text, rawBytes, tracked)
}

func (c *SearchCache) PutIfEpoch(epoch uint64, key, text string, rawBytes int, tracked []trackedFileStat) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epoch != epoch {
		return false
	}
	c.putLocked(key, text, rawBytes, tracked)
	return true
}

func (c *SearchCache) putLocked(key, text string, rawBytes int, tracked []trackedFileStat) {
	if el, ok := c.items[key]; ok {
		ent := el.Value.(*searchCacheEntry)
		ent.createdAt = time.Now()
		ent.text = text
		ent.rawBytes = rawBytes
		ent.tracked = tracked
		c.order.MoveToBack(el)
		return
	}
	for c.order.Len() >= maxSearchCacheItems {
		front := c.order.Front()
		if front == nil {
			break
		}
		old := front.Value.(*searchCacheEntry)
		c.order.Remove(front)
		delete(c.items, old.key)
	}
	ent := &searchCacheEntry{
		key:       key,
		createdAt: time.Now(),
		text:      text,
		rawBytes:  rawBytes,
		tracked:   tracked,
	}
	c.items[key] = c.order.PushBack(ent)
}

func (d Deps) currentConfig() config.Snapshot {
	if d.Config != nil {
		return d.Config.Current()
	}
	return config.Load(nil)
}

func (d Deps) denySensitive() bool {
	guard := strings.ToLower(strings.TrimSpace(d.currentConfig().SensitiveFileGuard))
	return guard != "off" && guard != "allow" && guard != "ignore"
}

func (d Deps) searchCacheTTL() time.Duration {
	ms := d.currentConfig().SearchCacheTTLMs
	if ms < 0 {
		return 0
	}
	if ms == 0 {
		return defaultSearchTTLMs * time.Millisecond
	}
	return time.Duration(ms) * time.Millisecond
}

func (d Deps) resolveWorkspace(ctx context.Context, c mcp.Call, cwdArg string, requireConfirmed bool) (pathutil.ConfirmedRoot, error) {
	wsRes := d.Workspace
	if wsRes == nil {
		wsRes = workspace.NewResolver(d.Config, nil)
	}
	var rl workspace.RootsLister
	if c.Session != nil {
		rl = c.Session
	}
	res, err := wsRes.Resolve(ctx, workspace.ResolveOptions{
		CwdArg:               cwdArg,
		Roots:                rl,
		ConversationID:       c.Meta.ConversationID,
		RootConversationID:   c.Meta.RootConversationID,
		ParentConversationID: c.Meta.ParentConversationID,
		SessionID:            c.Meta.SessionID,
		RequireConfirmed:     requireConfirmed,
	})
	if err != nil {
		return pathutil.ConfirmedRoot{}, err
	}
	return res.Root, nil
}

func (d Deps) sessionID(c mcp.Call, root pathutil.ConfirmedRoot) identity.SessionID {
	id := identity.Classify(identity.Bag{
		ConversationID:       c.Meta.ConversationID,
		RootConversationID:   c.Meta.RootConversationID,
		ParentConversationID: c.Meta.ParentConversationID,
		SessionID:            c.Meta.SessionID,
	})
	if id.Session != "" {
		return id.Session
	}
	return identity.AnonymousSession(string(root.Real()))
}

func (d Deps) recordEvent(ev store.Event) {
	if d.Store == nil {
		return
	}
	db, err := d.Store()
	if err != nil || db == nil {
		return
	}
	_, _ = db.RecordEvent(ev)
}

func (d Deps) recordVerification(sess identity.SessionID, v store.Verification) {
	if d.Store == nil {
		return
	}
	db, err := d.Store()
	if err != nil || db == nil {
		return
	}
	_, _ = db.RecordVerification(sess, v)
}

func (d Deps) recordModifiedFiles(sess identity.SessionID, paths []string, worktree, tool string) {
	if d.Store == nil || len(paths) == 0 {
		return
	}
	db, err := d.Store()
	if err != nil || db == nil {
		return
	}
	_, _ = db.RecordModifiedFile(sess, paths, worktree, tool)
}

func clampIntPtr(p *int, def, minV, maxV int) int {
	if p == nil {
		return def
	}
	v := *p
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func fitSectionsWaterFill(sections []string, maxChars int, budget utf8cap.Budget, sep string) string {
	if len(sections) == 0 {
		return ""
	}
	totalLimit := int(budget)
	if maxChars > 0 && (totalLimit <= 0 || maxChars < totalLimit) {
		totalLimit = maxChars
	}
	if totalLimit <= 0 {
		return ""
	}

	sepCost := utf8cap.EscapedLen(sep) * (len(sections) - 1)
	avail := totalLimit - sepCost
	if avail <= 0 {
		return utf8cap.TruncateEscaped(strings.Join(sections, sep), utf8cap.Budget(totalLimit))
	}

	wants := make([]int, len(sections))
	totalWant := 0
	for i, s := range sections {
		w := utf8cap.EscapedLen(s)
		wants[i] = w
		totalWant += w
	}
	if totalWant <= avail {
		return strings.Join(sections, sep)
	}

	allocs := utf8cap.WaterFill(wants, avail)
	out := make([]string, len(sections))
	const truncMarker = "\n... (truncated)"
	markerCost := utf8cap.EscapedLen(truncMarker)
	for i, s := range sections {
		if wants[i] <= allocs[i] {
			out[i] = s
			continue
		}
		b := allocs[i]
		if b > markerCost+20 {
			out[i] = utf8cap.TruncateEscaped(s, utf8cap.Budget(b-markerCost)) + truncMarker
		} else {
			out[i] = utf8cap.TruncateEscaped(s, utf8cap.Budget(b))
		}
	}
	return strings.Join(out, sep)
}

func normalizeCacheKey(p string) string {
	cleaned := filepath.Clean(p)
	slashed := filepath.ToSlash(cleaned)
	if runtime.GOOS == "windows" {
		return strings.ToLower(slashed)
	}
	return slashed
}
