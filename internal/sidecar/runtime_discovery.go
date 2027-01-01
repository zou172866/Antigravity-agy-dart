package sidecar

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"agy-dart/internal/lazyre"
	"agy-dart/internal/proc"
)

const (
	// RuntimeIconPath is the unauthenticated static UI asset probed for live instance verification.
	RuntimeIconPath = "/ui/favicon.svg"
	// RuntimeInstanceHeader carries "<mode>/<nonce>" on RuntimeIconPath responses.
	RuntimeInstanceHeader = "X-Agy-Dart-Instance"
)

var (
	reLiveMarkerFile = lazyre.New(`^([1-9]\d{0,9})-([1-9]\d{0,4})-([a-f0-9]{32})\.live$`)
)

// DashboardInstance represents a running standalone or hosted sidecar dashboard instance.
type DashboardInstance struct {
	Mode  string
	Nonce string
}

// NewDashboardInstance creates a DashboardInstance with a random 16-byte hex nonce.
func NewDashboardInstance(mode string) (*DashboardInstance, error) {
	if mode != "hosted" {
		mode = "standalone"
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	return &DashboardInstance{
		Mode:  mode,
		Nonce: hex.EncodeToString(b[:]),
	}, nil
}

// Headers returns the instance verification header when route matches RuntimeIconPath.
func (d *DashboardInstance) Headers(route string) map[string]string {
	if d == nil || route != RuntimeIconPath || d.Nonce == "" {
		return nil
	}
	return map[string]string{
		RuntimeInstanceHeader: d.Mode + "/" + d.Nonce,
	}
}

func runtimeRegistryDir(root, home string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", os.ErrNotExist
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", err
	}
	keyInput := realRoot
	if runtime.GOOS == "windows" {
		keyInput = strings.ToLower(realRoot)
	}
	sum := sha256.Sum256([]byte(keyInput))
	h := strings.TrimSpace(home)
	if h == "" {
		h, _ = os.UserHomeDir()
	}
	if h == "" {
		return "", os.ErrNotExist
	}
	return filepath.Join(h, ".agy-dart", "dashboards", hex.EncodeToString(sum[:])), nil
}

type liveRegistration struct {
	stale bool
	file  string
}

func scanLiveRegistrations(dir string) ([]liveRegistration, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []liveRegistration
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		m := reLiveMarkerFile.FindStringSubmatch(ent.Name())
		if len(m) != 4 {
			continue
		}
		pid64, err1 := strconv.ParseInt(m[1], 10, 64)
		port, err2 := strconv.Atoi(m[2])
		if err1 != nil || err2 != nil || pid64 < 1 || pid64 > 0x7fffffff || port < 1 || port > 65535 {
			continue
		}
		alive := proc.Alive(int(pid64))
		out = append(out, liveRegistration{
			stale: !alive,
			file:  filepath.Join(dir, ent.Name()),
		})
	}
	return out, nil
}

// Register creates a PID-bound marker file in the runtime registry and returns an
// idempotent unregister function. Fail-open when home or root is unavailable/read-only.
func (d *DashboardInstance) Register(root string, port int, home string) func() {
	if d == nil || port < 1 || port > 65535 || d.Nonce == "" {
		return nil
	}
	dir, err := runtimeRegistryDir(root, home)
	if err != nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil
	}
	if regs, rErr := scanLiveRegistrations(dir); rErr == nil {
		for _, reg := range regs {
			if reg.stale {
				_ = os.Remove(reg.file)
			}
		}
	}
	markerPath := filepath.Join(dir, fmt.Sprintf("%d-%d-%s.live", os.Getpid(), port, d.Nonce))
	f, err := os.OpenFile(markerPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil
	}
	_ = f.Close()

	var once sync.Once
	return func() {
		once.Do(func() {
			_ = os.Remove(markerPath)
		})
	}
}
