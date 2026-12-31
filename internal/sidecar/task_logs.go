package sidecar

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/lazyre"
)

// The dashboard only needs a task number and size, never the log contents or path.
type TaskLogAlert struct {
	ConversationID string `json:"conversationId"`
	FileName       string `json:"fileName"`
	SizeBytes      int64  `json:"sizeBytes"`
	State          string `json:"state"`
	Severity       string `json:"severity"`
}

type taskLogMonitor struct {
	mu       sync.Mutex
	sessions map[string]*taskLogSession
}

type taskLogSession struct {
	last   time.Time
	files  map[string]taskLogSample
	cursor int
	alert  *TaskLogAlert
}

type taskLogSample struct {
	size   int64
	mtime  time.Time
	active bool
	alert  *TaskLogAlert
}

// Only sample while the panel polls a specific conversation. A second viewer
// or manual refresh must not count as a second observation.
func (m *taskLogMonitor) check(env config.Env, id string, cfg config.Snapshot, now time.Time) *TaskLogAlert {
	if id == "" || isReservedIslandConvID(id) || string(identity.SanitizeConvID(id)) != id {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	warn, critical := int64(cfg.WatchdogTaskLogWarnBytes), int64(cfg.WatchdogTaskLogCriticalBytes)
	if !cfg.StallWatchdog || (warn == 0 && critical == 0) {
		m.sessions = nil
		return nil
	}
	if session := m.sessions[id]; session != nil && now.Sub(session.last) < 10*time.Second {
		return session.alert
	}
	if m.sessions == nil {
		m.sessions = make(map[string]*taskLogSession)
	}
	for key, session := range m.sessions {
		if now.Sub(session.last) > time.Minute {
			delete(m.sessions, key)
		}
	}
	session := m.sessions[id]
	if session == nil {
		session = &taskLogSession{}
		m.sessions[id] = session
	}
	session.last = now
	dir := openTaskLogDir(env, id)
	if dir == nil {
		*session = taskLogSession{last: now}
		return nil
	}
	defer dir.Close()
	session.sample(dir, id, warn, critical)
	return session.alert
}

func openTaskLogDir(env config.Env, id string) *os.Root {
	gemini, _ := env.Lookup("ANTIGRAVITY_GEMINI_DIR")
	bases := []string{strings.TrimSpace(gemini)}
	if home := env.Home(); home != "" {
		bases = append(bases, filepath.Join(home, ".gemini"))
	}
	for _, base := range bases {
		if !filepath.IsAbs(base) {
			continue
		}
		for _, host := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
			conv := filepath.Join(base, host, "brain", id)
			if st, err := os.Lstat(conv); err != nil || !st.IsDir() {
				continue
			}
			root, err := os.OpenRoot(conv)
			if err != nil {
				continue
			}
			tasks, err := root.OpenRoot(filepath.Join(".system_generated", "tasks"))
			root.Close()
			if err == nil {
				return tasks
			}
		}
	}
	return nil
}

var taskLogName = lazyre.New(`(?i)^task-[0-9]+\.log$`)

func (prev taskLogSample) observe(st fs.FileInfo, id string, warn, critical int64) taskLogSample {
	sample := taskLogSample{size: st.Size(), mtime: st.ModTime()}
	if prev.mtime.IsZero() || (sample.size <= prev.size && !sample.mtime.After(prev.mtime)) {
		return sample
	}
	sample.active = true
	level := "warn"
	if critical > 0 && sample.size >= critical && prev.active {
		level = "critical"
	} else if warn == 0 || sample.size < warn {
		return sample
	}
	state := "growing"
	if sample.size <= prev.size {
		state = "suspected_rewrite"
	}
	sample.alert = &TaskLogAlert{ConversationID: id, FileName: st.Name(), SizeBytes: sample.size, Severity: level, State: state}
	return sample
}

func (s *taskLogSession) sample(dir *os.Root, id string, warn, critical int64) {
	entries, _ := fs.ReadDir(dir.FS(), ".")
	entries = slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return !e.Type().IsRegular() || !taskLogName.MatchString(e.Name()) })
	// Recent tasks first. Rotate the older tail so busy workspaces don't need
	// a stat for every old log on every poll.
	const recent, batch = 96, 64
	if len(entries) > recent+batch {
		slices.SortFunc(entries, func(a, b fs.DirEntry) int {
			if n := len(b.Name()) - len(a.Name()); n != 0 {
				return n
			}
			return strings.Compare(b.Name(), a.Name())
		})
	}
	if s.cursor >= len(entries)-recent {
		s.cursor = 0
	}
	next := make(map[string]taskLogSample, len(entries))
	s.alert = nil
	for i, entry := range entries {
		name := entry.Name()
		sample, seen := s.files[name]
		if i < recent || (i >= recent+s.cursor && i < recent+s.cursor+batch) {
			st, err := dir.Lstat(name)
			if err != nil || !st.Mode().IsRegular() {
				continue
			}
			sample = sample.observe(st, id, warn, critical)
		} else if !seen {
			continue
		}
		next[name] = sample
		if a := sample.alert; a != nil && (s.alert == nil || a.Severity == "critical" && s.alert.Severity != "critical" ||
			a.Severity == s.alert.Severity && a.SizeBytes > s.alert.SizeBytes) {
			s.alert = a
		}
	}
	s.files = next
	s.cursor += batch
}
