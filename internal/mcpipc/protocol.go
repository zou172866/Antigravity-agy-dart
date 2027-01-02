package mcpipc

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	ProtocolVersion       = 1
	DefaultIdleTimeout    = 5 * time.Minute
	MaxHandshakeLineBytes = 64 * 1024
)

type DaemonState struct {
	Protocol   int    `json:"protocol"`
	Version    string `json:"version"`
	BinaryPath string `json:"binaryPath"`
	PID        int    `json:"pid"`
	Addr       string `json:"addr"`
	Token      string `json:"token"`
	StartedAt  int64  `json:"startedAt"`
}

type HandshakeRequest struct {
	Protocol         int               `json:"protocol"`
	Token            string            `json:"token"`
	Control          string            `json:"control,omitempty"`
	Server           string            `json:"server"`
	Profile          string            `json:"profile,omitempty"`
	Tools            string            `json:"tools,omitempty"`
	ToolsSet         bool              `json:"toolsSet,omitempty"`
	SchemaProfile    string            `json:"schemaProfile,omitempty"`
	SchemaProfileSet bool              `json:"schemaProfileSet,omitempty"`
	SchemaCompat     string            `json:"schemaCompat,omitempty"`
	SchemaCompatSet  bool              `json:"schemaCompatSet,omitempty"`
	SandboxTmp       bool              `json:"sandboxTmp,omitempty"`
	Cwd              string            `json:"cwd,omitempty"`
	Env              map[string]string `json:"env,omitempty"`
}

type HandshakeResponse struct {
	OK          bool   `json:"ok"`
	AckControl  string `json:"ackControl,omitempty"`
	Version     string `json:"version,omitempty"`
	PID         int    `json:"pid,omitempty"`
	ActiveConns int64  `json:"activeConns,omitempty"`
	Error       string `json:"error,omitempty"`
}

func DefaultStateDir(home string) string {
	if override := strings.TrimSpace(os.Getenv("AGY_DART_MCP_DAEMON_DIR")); override != "" {
		return filepath.Clean(override)
	}
	h := strings.TrimSpace(home)
	if h == "" {
		if uh, err := os.UserHomeDir(); err == nil {
			h = uh
		}
	}
	if h == "" {
		h = os.TempDir()
	}
	return filepath.Join(h, ".agy-dart", "mcp-daemon")
}

func evalSymlinksBestEffort(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	// Resolve the nearest existing ancestor so paths that do not exist yet
	// (e.g. context.db before first open) still expand Windows 8.3 short names
	// and macOS /var -> /private/var consistently before and after creation.
	cur := p
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, real)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Join(parts...)
		}
	}
}

func StateKey(home, dbPath, configPath string, sandboxTmp bool, daemonBin string) string {
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		if s == "" {
			return ""
		}
		if abs, err := filepath.Abs(s); err == nil {
			s = abs
		}
		s = evalSymlinksBestEffort(s)
		s = filepath.Clean(s)
		if runtime.GOOS == "windows" {
			s = strings.ToLower(s)
		}
		return s
	}

	h := fnv.New64a()
	writeField := func(k, v string) {
		_, _ = io.WriteString(h, k)
		_, _ = h.Write([]byte{'='})
		_, _ = io.WriteString(h, v)
		_, _ = h.Write([]byte{0})
	}
	writeField("home", norm(home))
	writeField("db", norm(dbPath))
	writeField("cfg", norm(configPath))
	if sandboxTmp {
		writeField("sandbox", "1")
	} else {
		writeField("sandbox", "0")
	}
	writeField("bin", norm(daemonBin))
	return fmt.Sprintf("%016x", h.Sum64())
}

func StatePaths(stateDir, stateKey string) (stateFile, startupLockFile, instanceLockFile string) {
	safeKey := sanitizeKey(stateKey)
	if safeKey == "" {
		safeKey = "default"
	}
	dir := filepath.Clean(stateDir)
	prefix := filepath.Join(dir, "daemon-"+safeKey)
	return prefix + ".json", prefix + ".start.lock", prefix + ".inst.lock"
}

func sanitizeKey(k string) string {
	var sb strings.Builder
	for i := 0; i < len(k) && sb.Len() < 64; i++ {
		c := k[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

func ValidateLoopbackAddr(addr string) bool {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func ReadState(path string) (DaemonState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return DaemonState{}, err
	}
	var st DaemonState
	if err := json.Unmarshal(raw, &st); err != nil {
		return DaemonState{}, err
	}
	if st.Protocol != ProtocolVersion || st.PID <= 0 || !ValidateLoopbackAddr(st.Addr) || len(st.Token) < 32 {
		return DaemonState{}, errors.New("invalid daemon state")
	}
	return st, nil
}

func WriteStateAtomic(path string, st DaemonState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := fmt.Sprintf("%s.%d.%d.tmp", path, os.Getpid(), time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return werr
	}
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(tmp)
		return cerr
	}
	if err := replaceFile(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func RemoveStateIfOwned(path string, pid int, token string) {
	st, err := ReadState(path)
	if err != nil {
		return
	}
	if st.PID == pid && st.Token == token {
		_ = os.Remove(path)
	}
}

func ForwardableEnv(environ []string) map[string]string {
	out := make(map[string]string)
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		if runtime.GOOS == "windows" {
			k = strings.ToUpper(k)
		}
		if strings.HasPrefix(k, "ANTIGRAVITY_") ||
			strings.HasPrefix(k, "AGY_DART_") ||
			strings.HasPrefix(k, "CONTEXT_MODE_") ||
			k == "VSCODE_CWD" || k == "CONVERSATION_ID" || k == "GEMINI_CONFIG_DIR" {
			out[k] = v
		}
	}
	return out
}

func WriteLine(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = w.Write(data)
	return err
}

func ReadLine(r *bufio.Reader, maxBytes int, dst any) error {
	if maxBytes <= 0 {
		maxBytes = MaxHandshakeLineBytes
	}
	line, err := readLineBounded(r, maxBytes, "ipc handshake line exceeds size limit")
	if err != nil {
		return err
	}
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" {
		return io.EOF
	}
	return json.Unmarshal([]byte(trimmed), dst)
}
