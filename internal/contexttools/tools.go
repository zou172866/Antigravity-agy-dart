package contexttools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

const (
	maxMCPAppHTMLBytes = 2 * 1024 * 1024
	maxInlinePreview   = 8200
	execPreviewBytes   = 1800
)

type Deps struct {
	Config                   *config.Provider
	Workspace                *workspace.Resolver
	Store                    func() (*store.DB, error)
	Host                     hostapi.Conversations
	Profile                  mcp.Profile
	Env                      config.Env
	FetchText                func(ctx context.Context, rawURL string, lim security.FetchLimits) (string, error)
	Now                      func() time.Time
	BrainRoots               []pathutil.Abs
	DisableDefaultBrainRoots bool
	AppStartTs               int64
	startedTs                int64
	issuedInstructions       *issuedInstructionCache
}

func (d Deps) env() config.Env {
	if d.Env != nil {
		return d.Env
	}
	return config.OSEnv()
}

func (d Deps) snapshot() config.Snapshot {
	if d.Config != nil {
		return d.Config.Current()
	}
	return config.Load(d.env())
}

func (d Deps) snapshotFor(workspaceDir string) config.Snapshot {
	if strings.TrimSpace(workspaceDir) == "" {
		return d.snapshot()
	}
	if d.Config != nil {
		return d.Config.CurrentForWorkspace(workspaceDir)
	}
	return config.LoadWithWorkspace(d.env(), workspaceDir)
}

func denySensitiveFor(snap config.Snapshot) bool {
	guard := strings.ToLower(strings.TrimSpace(snap.SensitiveFileGuard))
	return guard != "off" && guard != "allow" && guard != "ignore"
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d Deps) appStartTs(db *store.DB) int64 {
	if d.AppStartTs > 0 {
		return d.AppStartTs
	}
	if db != nil {
		if ts, ok, err := store.GetMeta(db.Q, store.KeyAppStartTs()); err == nil && ok && ts > 0 {
			return ts
		}
	}
	if d.startedTs > 0 {
		return d.startedTs
	}
	return d.now().UnixMilli()
}

func (d Deps) fetchText(ctx context.Context, rawURL string, lim security.FetchLimits) (string, error) {
	if d.FetchText != nil {
		return d.FetchText(ctx, rawURL, lim)
	}
	return security.FetchText(ctx, rawURL, lim)
}

func (d Deps) openStore() (*store.DB, error) {
	if d.Store == nil {
		return nil, fmt.Errorf("store provider is nil")
	}
	return d.Store()
}

func Tools(d Deps) []mcp.Tool {
	if d.issuedInstructions == nil {
		d.issuedInstructions = newIssuedInstructionCache()
	}
	if d.startedTs <= 0 {
		d.startedTs = d.now().UnixMilli()
	}
	tools := make([]mcp.Tool, 0, len(toolSpecs))
	for _, spec := range toolSpecs {
		s := spec
		tools = append(tools, buildTool(s, d.Profile, func(t mcp.Tool) mcp.Tool {
			switch s.name {
			case "ctx_batch":
				t.Timeout = 300 * time.Second
				t.Call = func(ctx context.Context, c mcp.Call) mcp.Reply { return d.callBatch(ctx, c) }
			case "ctx_doctor":
				t.Timeout = 30 * time.Second
				t.Call = func(ctx context.Context, c mcp.Call) mcp.Reply { return d.callDoctor(ctx, c) }
			case "ctx_execute":
				t.Timeout = 310 * time.Second
				t.Call = func(ctx context.Context, c mcp.Call) mcp.Reply { return d.callExecute(ctx, c) }
			case "ctx_index":
				t.Timeout = 60 * time.Second
				t.Call = func(ctx context.Context, c mcp.Call) mcp.Reply { return d.callIndex(ctx, c) }
			case "ctx_purge":
				t.Timeout = 30 * time.Second
				t.Call = func(ctx context.Context, c mcp.Call) mcp.Reply { return d.callPurge(ctx, c) }
			case "ctx_resume":
				t.Timeout = 30 * time.Second
				t.Call = func(ctx context.Context, c mcp.Call) mcp.Reply { return d.callResume(ctx, c) }
			case "ctx_search":
				t.Timeout = 30 * time.Second
				t.Call = func(ctx context.Context, c mcp.Call) mcp.Reply { return d.callSearch(ctx, c) }
			case "ctx_stats":
				t.Timeout = 30 * time.Second
				t.Call = func(ctx context.Context, c mcp.Call) mcp.Reply { return d.callStats(ctx, c) }
			}
			return t
		}))
	}
	return tools
}

func Resources(version string) []mcp.Resource {
	return []mcp.Resource{
		{
			URI:         MCPAppResourceURI,
			Name:        "agy-dart Diagnostics",
			Description: "Interactive inline card for agy-dart context savings (ctx_stats) and runtime health (ctx_doctor).",
			MIME:        mcp.MCPAppMIMEType,
			Meta:        json.RawMessage(`{"ui":{"prefersBorder":true}}`),
			UIOnly:      true,
			Read: func() ([]byte, error) {
				return readDiagnosticsHTML(version)
			},
		},
	}
}

func readDiagnosticsHTML(version string) ([]byte, error) {
	if override := strings.TrimSpace(os.Getenv("AGY_DART_MCP_APP_HTML")); override != "" {
		lower := strings.ToLower(override)
		if strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") {
			if abs, err := filepath.Abs(override); err == nil {
				if st, err := os.Stat(abs); err == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() <= maxMCPAppHTMLBytes {
					if data, err := os.ReadFile(abs); err == nil {
						return data, nil
					}
				}
			}
		}
	}
	return agydart.Diagnostics(version), nil
}

func parseArgs[T any](raw json.RawMessage) (T, error) {
	var out T
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("invalid arguments: %w", err)
	}
	return out, nil
}

func (d Deps) resolveCwd(ctx context.Context, c mcp.Call, argCwd string, requireConfirmed bool) (pathutil.ConfirmedRoot, bool, error) {
	var rl workspace.RootsLister
	if c.Session != nil {
		rl = c.Session
	}
	if d.Workspace != nil {
		res, err := d.Workspace.Resolve(ctx, workspace.ResolveOptions{
			CwdArg:               argCwd,
			Roots:                rl,
			ConversationID:       c.Meta.ConversationID,
			RootConversationID:   c.Meta.RootConversationID,
			ParentConversationID: c.Meta.ParentConversationID,
			SessionID:            c.Meta.SessionID,
			RequireConfirmed:     requireConfirmed,
		})
		if err != nil {
			return pathutil.ConfirmedRoot{}, false, err
		}
		return res.Root, res.Confirmed, nil
	}
	target := strings.TrimSpace(argCwd)
	if target == "" {
		target = d.env().Cwd()
	}
	if target == "" {
		var err error
		target, err = os.Getwd()
		if err != nil {
			return pathutil.ConfirmedRoot{}, false, err
		}
	} else {
		target = pathutil.ExpandHome(target, d.env().Home())
	}
	cr, err := pathutil.ConfirmRoot(target)
	if err != nil {
		return pathutil.ConfirmedRoot{}, false, err
	}
	confirmed := strings.TrimSpace(argCwd) != "" && filepath.IsAbs(target)
	if !confirmed && pathutil.InsideInstalledPlugin(cr.Real()) {
		return pathutil.ConfirmedRoot{}, false, fmt.Errorf(
			"Workspace root could not be determined (server cwd is inside plugin directory '%s'). Pass the active workspace absolute path in 'cwd'.",
			cr.Real(),
		)
	}
	if requireConfirmed && !confirmed {
		return pathutil.ConfirmedRoot{}, false, fmt.Errorf("workspace root could not be confirmed; pass an active workspace absolute path in 'cwd'")
	}
	return cr, confirmed, nil
}

func (d Deps) resolveSession(c mcp.Call, cr pathutil.ConfirmedRoot, isHostAttributed bool, argSessionID, argConvID string) (sessionID identity.SessionID, directConvID identity.ConvID) {
	hostIDs := []string{
		c.Meta.RootConversationID,
		c.Meta.ParentConversationID,
		c.Meta.ConversationID,
		c.Meta.SessionID,
	}
	argIDs := []string{argSessionID, argConvID}

	var candidates []string
	if isHostAttributed {
		candidates = append(candidates, hostIDs...)
		candidates = append(candidates, argIDs...)
	} else {
		candidates = append(candidates, argIDs...)
		candidates = append(candidates, hostIDs...)
	}

	var chosen identity.ConvID
	for _, raw := range candidates {
		if cid := identity.SanitizeConvID(raw); cid != "" {
			chosen = cid
			break
		}
	}

	directCandidates := []string{argConvID, argSessionID, c.Meta.ConversationID, c.Meta.SessionID}
	for _, raw := range directCandidates {
		if cid := identity.SanitizeConvID(raw); cid != "" {
			directConvID = cid
			break
		}
	}

	if chosen != "" {
		return identity.SessionID(chosen), directConvID
	}

	if envRoot := d.env(); envRoot != nil {
		for _, k := range []string{"ANTIGRAVITY_ROOT_CONVERSATION_ID", "ANTIGRAVITY_PARENT_CONVERSATION_ID", "ANTIGRAVITY_CONVERSATION_ID", "CONVERSATION_ID"} {
			if v, ok := envRoot.Lookup(k); ok {
				if cid := identity.SanitizeConvID(v); cid != "" {
					if directConvID == "" {
						directConvID = cid
					}
					return identity.SessionID(cid), directConvID
				}
			}
		}
	}

	return identity.AnonymousSession(string(cr.Real())), directConvID
}

func isAnonymousSession(id identity.SessionID) bool {
	return strings.HasPrefix(string(id), "workspace:")
}

func randomReceiptHex() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

func executionPreview(text string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(text) <= maxBytes {
		return text
	}
	if maxBytes < 64 {
		return utf8cap.Truncate(text, maxBytes)
	}
	marker := "\n... [middle omitted] ...\n"
	avail := maxBytes - len(marker)
	if avail <= 16 {
		return utf8cap.Truncate(text, maxBytes)
	}
	headBudget := (avail * 60) / 100
	tailBudget := avail - headBudget
	head := utf8cap.Truncate(text, headBudget)
	tail := utf8cap.Truncate(reverseTailSlice(text, tailBudget), tailBudget)
	return head + marker + tail
}

var previewErrorAnchors = []string{
	"error", "fatal", "panic", "exception", "traceback", "failed", "failure", "exit=", "assertion",
}

func tokenizePreviewIntent(intent string) []string {
	if strings.TrimSpace(intent) == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() >= 2 {
			tok := cur.String()
			if _, ok := seen[tok]; !ok {
				seen[tok] = struct{}{}
				tokens = append(tokens, tok)
			}
		}
		cur.Reset()
	}
	for i := 0; i < len(intent); i++ {
		c := intent[i]
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c >= 0x80 {
			cur.WriteByte(c)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

// executionPreviewForIntent combines mksglu/context-mode (ADR-0016 budgeted greedy
// selection sorted back to reading order) with rtk-ai/rtk error-anchor preservation
// so buried failure/intent lines are never dropped by blind head/tail slicing.
func executionPreviewForIntent(text, intent string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(text) <= maxBytes {
		return text
	}
	if maxBytes < 128 {
		return executionPreview(text, maxBytes)
	}
	lines := strings.Split(text, "\n")
	if len(lines) < 4 {
		return executionPreview(text, maxBytes)
	}

	intentTokens := tokenizePreviewIntent(intent)
	type scoredLine struct {
		idx   int
		score int
	}
	var hits []scoredLine
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lower := strings.ToLower(line)
		score := 0
		for _, anchor := range previewErrorAnchors {
			if strings.Contains(lower, anchor) {
				score += 10
				break
			}
		}
		for _, tok := range intentTokens {
			if strings.Contains(lower, tok) {
				score += 4
			}
		}
		if score > 0 {
			hits = append(hits, scoredLine{idx: i, score: score})
		}
	}
	if len(hits) == 0 {
		return executionPreview(text, maxBytes)
	}

	// Highest score first; ties favor later/newest lines (ADR-0016).
	sort.Slice(hits, func(a, b int) bool {
		if hits[a].score != hits[b].score {
			return hits[a].score > hits[b].score
		}
		return hits[a].idx > hits[b].idx
	})

	selected := make(map[int]string)
	// Reserve headroom for omit markers between non-contiguous selected spans.
	omitReserve := 256
	if omitReserve > maxBytes/4 {
		omitReserve = maxBytes / 4
	}
	lineBudget := maxBytes - omitReserve
	used := 0
	const singleLineCap = 400

	tryPick := func(idx int) bool {
		if idx < 0 || idx >= len(lines) {
			return false
		}
		if _, exists := selected[idx]; exists {
			return true
		}
		line := lines[idx]
		if len(line) > singleLineCap {
			line = utf8cap.Truncate(line, singleLineCap)
		}
		cost := len(line) + 1
		if used+cost > lineBudget {
			return false
		}
		selected[idx] = line
		used += cost
		return true
	}

	for _, h := range hits {
		tryPick(h.idx)
	}
	if len(selected) == 0 {
		return executionPreview(text, maxBytes)
	}
	// Fill remaining budget with brief head/tail context for orientation.
	for i := 0; i < 2 && i < len(lines); i++ {
		tryPick(i)
	}
	for i := len(lines) - 2; i < len(lines); i++ {
		tryPick(i)
	}

	// Restore original reading order.
	idxs := make([]int, 0, len(selected))
	for idx := range selected {
		idxs = append(idxs, idx)
	}
	sort.Ints(idxs)

	var b strings.Builder
	b.Grow(used + omitReserve)
	prev := -1
	for _, idx := range idxs {
		if prev == -1 && idx > 0 {
			b.WriteString(fmt.Sprintf("... [omitted %d lines] ...\n", idx))
		} else if prev >= 0 && idx > prev+1 {
			b.WriteString(fmt.Sprintf("\n... [omitted %d lines] ...\n", idx-prev-1))
		} else if prev >= 0 {
			b.WriteByte('\n')
		}
		b.WriteString(selected[idx])
		prev = idx
	}
	if prev < len(lines)-1 {
		b.WriteString(fmt.Sprintf("\n... [omitted %d lines] ...", len(lines)-1-prev))
	}

	out := b.String()
	if len(out) > maxBytes {
		return utf8cap.Truncate(out, maxBytes)
	}
	return out
}

func reverseTailSlice(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && (s[start]&0xC0) == 0x80 {
		start++
	}
	return s[start:]
}

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
	}
	if n < 1024*1024*1024 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1024.0*1024.0))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1024.0*1024.0*1024.0))
}

func uiSupported(c mcp.Call) bool {
	return c.Session != nil && c.Session.SupportsUI()
}
