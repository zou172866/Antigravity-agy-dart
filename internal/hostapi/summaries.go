package hostapi

import (
	"agy-dart/internal/lazyre"
	"container/list"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
)

const (
	defaultBurstWindowMs   = 250
	minValidEpochMs        = 946684800000
	maxAnnotationFileBytes = 64 * 1024
	summaryCacheMaxEntries = 256
	summaryCacheTTL        = 10 * time.Second
)

type summaryCacheEntry struct {
	key          identity.ConvID
	checkedPaths []string
	diskStamp    string
	expiresAt    time.Time
	summary      Summary
	ok           bool
}

type summaryLRU struct {
	mu    sync.Mutex
	cap   int
	items map[identity.ConvID]*list.Element
	order *list.List
	opens atomic.Int64
}

func newSummaryLRU(capacity int) *summaryLRU {
	if capacity <= 0 {
		capacity = summaryCacheMaxEntries
	}
	return &summaryLRU{
		cap:   capacity,
		items: make(map[identity.ConvID]*list.Element, capacity),
		order: list.New(),
	}
}

func (l *summaryLRU) get(k identity.ConvID, now time.Time) (Summary, bool, bool) {
	if l == nil {
		return Summary{}, false, false
	}
	l.mu.Lock()
	el, ok := l.items[k]
	if !ok {
		l.mu.Unlock()
		return Summary{}, false, false
	}
	ent := el.Value.(summaryCacheEntry)
	if !now.Before(ent.expiresAt) || len(ent.checkedPaths) == 0 || ent.diskStamp == "" {
		l.mu.Unlock()
		return Summary{}, false, false
	}
	checked := ent.checkedPaths
	expectedStamp := ent.diskStamp
	l.mu.Unlock()

	if buildSummaryDiskStamp(checked, k) != expectedStamp {
		return Summary{}, false, false
	}

	l.mu.Lock()
	if curEl, exists := l.items[k]; exists && curEl == el {
		l.order.MoveToFront(curEl)
	}
	l.mu.Unlock()
	return ent.summary, ent.ok, true
}

func (l *summaryLRU) put(k identity.ConvID, checkedPaths []string, diskStamp string, now time.Time, sum Summary, found bool) {
	if l == nil || len(checkedPaths) == 0 || diskStamp == "" {
		return
	}
	copiedPaths := append([]string(nil), checkedPaths...)
	ent := summaryCacheEntry{
		key:          k,
		checkedPaths: copiedPaths,
		diskStamp:    diskStamp,
		expiresAt:    now.Add(summaryCacheTTL),
		summary:      sum,
		ok:           found,
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, ok := l.items[k]; ok {
		el.Value = ent
		l.order.MoveToFront(el)
		return
	}
	for l.order.Len() >= l.cap {
		back := l.order.Back()
		if back == nil {
			break
		}
		evicted := l.order.Remove(back).(summaryCacheEntry)
		delete(l.items, evicted.key)
	}
	l.items[k] = l.order.PushFront(ent)
}

func (l *summaryLRU) len() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.order.Len()
}

func statSignature(p string) string {
	info, err := os.Stat(p)
	if err != nil {
		return "-"
	}
	return strconv.FormatInt(info.Size(), 10) + ":" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
}

func buildSummaryDiskStamp(dbPaths []string, safeID identity.ConvID) string {
	if len(dbPaths) == 0 {
		return ""
	}
	parts := make([]string, 0, len(dbPaths))
	for _, dbPath := range dbPaths {
		agRoot := filepath.Dir(dbPath)
		annPath := filepath.Join(agRoot, "annotations", string(safeID)+".pbtxt")
		parts = append(parts, statSignature(dbPath)+"/"+statSignature(dbPath+"-wal")+"/"+statSignature(annPath))
	}
	return strings.Join(parts, "|")
}

var (
	rePbtxtArchived = lazyre.New(`(?i)(?:^|[\s;,])archived\s*:\s*(true|false|1|0)(?:$|[\s;,])`)
	rePbtxtSeconds  = lazyre.New(`(?i)(?:^|[\s;,])seconds\s*:\s*(-?\d+)(?:$|[\s;,])`)
	rePbtxtNanos    = lazyre.New(`(?i)(?:^|[\s;,])nanos\s*:\s*(\d+)(?:$|[\s;,])`)
)

func (c *client) Summary(convID identity.ConvID) (Summary, bool) {
	safeID := identity.SanitizeConvID(string(convID))
	if safeID == "" {
		return Summary{}, false
	}

	dbPaths := c.candidateSummaryDBPaths()
	now := time.Now()
	if c.summaryLRU != nil {
		if sum, ok, hit := c.summaryLRU.get(safeID, now); hit {
			return sum, ok
		}
	}

	var fallbackArchived bool
	for idx, dbPath := range dbPaths {
		agRoot := filepath.Dir(dbPath)
		annArchived := readAnnotationArchived(agRoot, safeID)
		if annArchived != nil && *annArchived {
			fallbackArchived = true
		}

		if _, err := os.Stat(dbPath); err != nil {
			continue
		}
		if c.summaryLRU != nil {
			c.summaryLRU.opens.Add(1)
		}
		db, err := sqlite.Open(dbPath, sqlite.Options{
			ReadOnly:    true,
			BusyTimeout: 50 * time.Millisecond,
		})
		if err != nil {
			continue
		}
		sum, ok, qerr := querySummaryRow(db, safeID, annArchived)
		_ = db.Close()
		if qerr != nil {
			return Summary{Archived: fallbackArchived}, false
		}
		if ok {
			if c.summaryLRU != nil {
				checked := dbPaths[:idx+1]
				c.summaryLRU.put(safeID, checked, buildSummaryDiskStamp(checked, safeID), now, sum, true)
			}
			return sum, true
		}
	}

	miss := Summary{Archived: fallbackArchived}
	if c.summaryLRU != nil {
		c.summaryLRU.put(safeID, dbPaths, buildSummaryDiskStamp(dbPaths, safeID), now, miss, false)
	}
	return miss, false
}

func (c *client) candidateSummaryDBPaths() []string {
	var raw []string
	if c.opts.SummaryDBPath != "" {
		raw = append(raw, string(c.opts.SummaryDBPath))
	}
	if envDir := strings.TrimSpace(os.Getenv("ANTIGRAVITY_GEMINI_DIR")); envDir != "" {
		for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
			raw = append(raw, filepath.Join(envDir, sub, "conversation_summaries.db"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
			raw = append(raw, filepath.Join(home, ".gemini", sub, "conversation_summaries.db"))
		}
	}
	seen := make(map[string]struct{}, len(raw))
	var out []string
	for _, p := range raw {
		abs, err := pathutil.Resolve("", p)
		if err != nil {
			continue
		}
		k := pathutil.Key(abs)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, string(abs))
	}
	return out
}

func isSchemaProbeError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such column") || strings.Contains(msg, "no such table")
}

func querySummaryRow(db *sql.DB, safeID identity.ConvID, annArchived *bool) (Summary, bool, error) {
	queries := []string{
		"SELECT title, workspace_uris, parent_conversation_id, nesting_depth, agent_name, killed, archived, last_user_input_time FROM conversation_summaries WHERE conversation_id = ? LIMIT 1",
		"SELECT title, workspace_uris, parent_conversation_id, nesting_depth, agent_name, killed, last_user_input_time FROM conversation_summaries WHERE conversation_id = ? LIMIT 1",
		"SELECT title, workspace_uris, parent_conversation_id, nesting_depth, agent_name, killed, archived FROM conversation_summaries WHERE conversation_id = ? LIMIT 1",
		"SELECT title, workspace_uris, parent_conversation_id, nesting_depth, agent_name, killed FROM conversation_summaries WHERE conversation_id = ? LIMIT 1",
		"SELECT title, workspace_uris, parent_conversation_id, nesting_depth, agent_name FROM conversation_summaries WHERE conversation_id = ? LIMIT 1",
		"SELECT title, workspace_uris FROM conversation_summaries WHERE conversation_id = ? LIMIT 1",
	}

	for idx, q := range queries {
		var title, wsURIs, parentID, agentName, lastInput sql.NullString
		var depth sql.NullInt64
		var killed, archived sql.NullBool
		var err error

		switch idx {
		case 0:
			err = db.QueryRow(q, string(safeID)).Scan(&title, &wsURIs, &parentID, &depth, &agentName, &killed, &archived, &lastInput)
		case 1:
			err = db.QueryRow(q, string(safeID)).Scan(&title, &wsURIs, &parentID, &depth, &agentName, &killed, &lastInput)
		case 2:
			err = db.QueryRow(q, string(safeID)).Scan(&title, &wsURIs, &parentID, &depth, &agentName, &killed, &archived)
		case 3:
			err = db.QueryRow(q, string(safeID)).Scan(&title, &wsURIs, &parentID, &depth, &agentName, &killed)
		case 4:
			err = db.QueryRow(q, string(safeID)).Scan(&title, &wsURIs, &parentID, &depth, &agentName)
		case 5:
			err = db.QueryRow(q, string(safeID)).Scan(&title, &wsURIs)
		}
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return Summary{}, false, nil
			}
			if isSchemaProbeError(err) {
				continue
			}
			return Summary{}, false, err
		}

		isArch := archived.Bool
		if annArchived != nil {
			isArch = *annArchived
		}
		pID := identity.SanitizeConvID(parentID.String)
		d := int(max(0, depth.Int64))
		isSub := (pID != "" && pID != safeID) || d > 0 || identity.SubagentRoleRE.MatchString(agentName.String)

		return Summary{
			Found:                true,
			IdentityKnown:        idx < len(queries)-1, // The legacy title/workspace query has no role columns.
			Title:                strings.TrimSpace(title.String),
			Cwd:                  strings.TrimSpace(wsURIs.String),
			IsSubagent:           isSub,
			Killed:               killed.Bool,
			Archived:             isArch,
			ParentConversationID: pID,
			NestingDepth:         d,
			AgentName:            strings.TrimSpace(agentName.String),
			LastUserInputMs:      parseSummaryTimestampMs(lastInput.String),
		}, true, nil
	}
	return Summary{}, false, nil
}

func parseSummaryTimestampMs(raw string) int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "0001-") || strings.HasPrefix(trimmed, "0000-") {
		return 0
	}
	if f, err := strconv.ParseFloat(trimmed, 64); err == nil && f > 0 {
		if f >= minValidEpochMs {
			return int64(f)
		}
		if f >= minValidEpochMs/1000 && f < 1e11 {
			return int64(f * 1000)
		}
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		ms := t.UnixMilli()
		if ms >= minValidEpochMs {
			return ms
		}
	}
	return 0
}

func readBoundedAnnotationFile(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxAnnotationFileBytes))
}

func readAnnotationArchived(agRoot string, safeID identity.ConvID) *bool {
	annPath := filepath.Join(agRoot, "annotations", string(safeID)+".pbtxt")
	data, err := readBoundedAnnotationFile(annPath)
	if err != nil || len(data) == 0 {
		return nil
	}
	arch, _, _ := ParseAnnotationViewMetadata(string(data))
	return arch
}

func ParseAnnotationViewMetadata(rawText string) (archived *bool, title string, viewMs int64) {
	archived, title, viewMs, _ = parseAnnotationViewMetadata(rawText)
	return archived, title, viewMs
}

func parseAnnotationViewMetadata(rawText string) (archived *bool, title string, viewMs int64, sideQuestions []identity.ConvID) {
	if rawText == "" {
		return nil, "", 0, nil
	}
	var topLevel strings.Builder
	var depth int
	var quote byte
	var escaped bool
	var inComment bool
	var token strings.Builder
	var lastTopKey string
	var expectColon bool
	var captureStrKey string
	var strBuf strings.Builder
	var captureView bool
	var viewBuf strings.Builder

	flushToken := func() {
		if token.Len() == 0 {
			return
		}
		t := token.String()
		token.Reset()
		if depth == 0 {
			if t == "title" || t == "last_user_view_time" || t == "side_question_cascade_ids" {
				lastTopKey = t
				expectColon = true
			} else {
				lastTopKey = ""
				expectColon = false
			}
		}
	}

	for i := 0; i < len(rawText); i++ {
		ch := rawText[i]
		if inComment {
			if ch == '\n' || ch == '\r' {
				inComment = false
				if depth == 0 {
					topLevel.WriteByte(' ')
				}
			}
			continue
		}
		if quote != 0 {
			if escaped {
				if captureStrKey != "" {
					strBuf.WriteByte('\\')
					strBuf.WriteByte(ch)
				}
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == quote {
				quote = 0
				if captureStrKey != "" {
					val := unescapePbtxtString(strBuf.String())
					if captureStrKey == "title" {
						title = val
					} else if captureStrKey == "side_question_cascade_ids" {
						if sid := identity.SanitizeConvID(val); sid != "" {
							sideQuestions = append(sideQuestions, sid)
						}
					}
					captureStrKey = ""
					strBuf.Reset()
					lastTopKey = ""
				}
				if depth == 0 {
					topLevel.WriteByte(' ')
				}
			} else if captureStrKey != "" {
				strBuf.WriteByte(ch)
			}
			continue
		}
		if ch == '#' {
			flushToken()
			inComment = true
			continue
		}
		if ch == '"' || ch == '\'' {
			flushToken()
			quote = ch
			if depth == 0 && (lastTopKey == "title" || lastTopKey == "side_question_cascade_ids") && !expectColon {
				captureStrKey = lastTopKey
				strBuf.Reset()
			} else if depth == 0 {
				lastTopKey = ""
				expectColon = false
			}
			continue
		}
		if ch == '{' || ch == '<' {
			flushToken()
			if depth == 0 && lastTopKey == "last_user_view_time" {
				captureView = true
				viewBuf.Reset()
				lastTopKey = ""
				expectColon = false
			} else if depth == 0 {
				lastTopKey = ""
				expectColon = false
			}
			if depth == 0 {
				topLevel.WriteByte(' ')
			}
			depth++
			continue
		}
		if ch == '}' || ch == '>' {
			flushToken()
			if depth > 0 {
				depth--
			}
			if depth == 0 {
				topLevel.WriteByte(' ')
			}
			if depth == 0 && captureView {
				captureView = false
				vb := viewBuf.String()
				viewBuf.Reset()
				secM := rePbtxtSeconds.FindStringSubmatch(vb)
				nanoM := rePbtxtNanos.FindStringSubmatch(vb)
				var sec, nanos int64
				if len(secM) > 1 {
					sec, _ = strconv.ParseInt(secM[1], 10, 64)
				}
				if len(nanoM) > 1 {
					nanos, _ = strconv.ParseInt(nanoM[1], 10, 64)
				}
				if sec > 0 {
					if nanos < 0 || nanos >= 1_000_000_000 {
						nanos = 0
					}
					ms := sec*1000 + nanos/1_000_000
					if ms >= minValidEpochMs {
						viewMs = ms
					}
				}
			}
			continue
		}
		if captureView && depth == 1 {
			viewBuf.WriteByte(ch)
			continue
		}
		if depth == 0 {
			topLevel.WriteByte(ch)
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
				token.WriteByte(ch)
			} else {
				flushToken()
				if ch == ':' && expectColon {
					expectColon = false
				} else if ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' {
					lastTopKey = ""
					expectColon = false
				}
			}
		}
	}

	matches := rePbtxtArchived.FindAllStringSubmatch(topLevel.String(), -1)
	if len(matches) > 0 {
		last := strings.ToLower(matches[len(matches)-1][1])
		v := last == "true" || last == "1"
		archived = &v
	}
	return archived, title, viewMs, sideQuestions
}

func unescapePbtxtString(raw string) string {
	if raw == "" {
		return ""
	}
	var out []byte
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch != '\\' || i+1 >= len(raw) {
			out = append(out, ch)
			continue
		}
		next := raw[i+1]
		if next >= '0' && next <= '7' {
			end := min(len(raw), i+4)
			j := i + 2
			for j < end && raw[j] >= '0' && raw[j] <= '7' {
				j++
			}
			if val, err := strconv.ParseUint(raw[i+1:j], 8, 8); err == nil {
				out = append(out, byte(val))
			}
			i = j - 1
			continue
		}
		if (next == 'x' || next == 'X') && i+3 < len(raw) {
			if val, err := strconv.ParseUint(raw[i+2:i+4], 16, 8); err == nil {
				out = append(out, byte(val))
				i += 3
				continue
			}
		}
		switch next {
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		default:
			out = append(out, next)
		}
		i++
	}
	return string(out)
}

type AnnotationEntry struct {
	ConvID   identity.ConvID
	Title    string
	Archived bool
	ViewMs   int64
	MtimeMs  int64
}

type BurstTracker struct {
	mu            sync.Mutex
	burstWindowMs int64
	burstStartMs  int64
	departing     identity.ConvID
	dir           pathutil.Abs
	files         map[identity.ConvID]cachedAnnotation
	sideQuestions map[identity.ConvID]struct{}
}

type cachedAnnotation struct {
	modTime       time.Time
	size          int64
	entry         AnnotationEntry
	sideQuestions []identity.ConvID
}

func NewBurstTracker(burstWindowMs int64) *BurstTracker {
	if burstWindowMs <= 0 {
		burstWindowMs = defaultBurstWindowMs
	}
	return &BurstTracker{burstWindowMs: burstWindowMs}
}

func (b *BurstTracker) selectView(entries []AnnotationEntry, prevConvID identity.ConvID, eligible func(identity.ConvID) bool) (AnnotationEntry, bool) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].ViewMs != entries[j].ViewMs {
			return entries[i].ViewMs > entries[j].ViewMs
		}
		return entries[i].MtimeMs > entries[j].MtimeMs
	})

	var best AnnotationEntry
	var latest int64
	for _, e := range entries {
		if e.ViewMs <= 0 || latest-e.ViewMs > b.burstWindowMs {
			break
		}
		if e.Archived || e.ConvID == "" {
			continue
		}
		if _, isSideQ := b.sideQuestions[e.ConvID]; isSideQ {
			continue
		}
		// Only probe identity near the latest eligible view.
		if eligible != nil && !eligible(e.ConvID) {
			continue
		}
		if latest == 0 {
			latest = e.ViewMs
			// Departing and arriving writes may straddle a poll. Keep the
			// pre-switch ID for this entire burst, regardless of write order.
			if latest < b.burstStartMs || latest-b.burstStartMs > b.burstWindowMs {
				b.burstStartMs = latest
				b.departing = identity.SanitizeConvID(string(prevConvID))
			}
			best = e
		} else if e.ConvID != b.departing && (best.ConvID == b.departing || e.MtimeMs > best.MtimeMs) {
			best = e
		}
	}
	return best, best.ConvID != ""
}

// ActiveView observes in-place edits as well as file creation. Directory mtime
// alone misses switches between existing conversations.
func (b *BurstTracker) ActiveView(annotationsDir pathutil.Abs, prevConvID identity.ConvID, eligible func(identity.ConvID) bool) (AnnotationEntry, bool) {
	if annotationsDir == "" {
		return AnnotationEntry{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	dirEntries, err := os.ReadDir(string(annotationsDir))
	if err != nil {
		return AnnotationEntry{}, false
	}
	files := make(map[identity.ConvID]cachedAnnotation, len(dirEntries))
	entries := make([]AnnotationEntry, 0, len(dirEntries))
	sideQuestions := make(map[identity.ConvID]struct{})
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(strings.ToLower(de.Name()), ".pbtxt") {
			continue
		}
		idRaw := strings.TrimSuffix(de.Name(), filepath.Ext(de.Name()))
		cid := identity.SanitizeConvID(idRaw)
		if cid == "" {
			continue
		}
		info, err := de.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		cached, ok := b.files[cid]
		if b.dir != annotationsDir || !ok || cached.modTime != info.ModTime() || cached.size != info.Size() {
			data, err := readBoundedAnnotationFile(filepath.Join(string(annotationsDir), de.Name()))
			if err != nil {
				continue
			}
			arch, title, viewMs, sideQs := parseAnnotationViewMetadata(string(data))
			cached = cachedAnnotation{
				modTime: info.ModTime(),
				size:    info.Size(),
				entry: AnnotationEntry{
					ConvID: cid, Title: title, Archived: arch != nil && *arch,
					ViewMs: viewMs, MtimeMs: info.ModTime().UnixMilli(),
				},
				sideQuestions: sideQs,
			}
		}
		files[cid] = cached
		entries = append(entries, cached.entry)
		for _, sid := range cached.sideQuestions {
			sideQuestions[sid] = struct{}{}
		}
	}
	b.dir, b.files, b.sideQuestions = annotationsDir, files, sideQuestions
	return b.selectView(entries, prevConvID, eligible)
}

// IsSideQuestion reports whether id was listed under a parent conversation's
// side_question_cascade_ids in the latest scanned annotations snapshot.
func (b *BurstTracker) IsSideQuestion(id identity.ConvID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.sideQuestions[id]
	return ok
}

// Title returns the observed title for a target, including a pinned one.
func (b *BurstTracker) Title(id identity.ConvID) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.files[id].entry.Title
}
