package sidecar

import (
	"agy-dart/internal/lazyre"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy-dart/internal/proc"
)

const (
	// PanelEntry is the Antigravity hosted sidecar panel entry URL.
	PanelEntry = "sidecar://agy-dart/dashboard/"
	// RuntimeIconPath is the unauthenticated static UI asset probed for live instance verification.
	RuntimeIconPath = "/ui/favicon.svg"
	// RuntimeInstanceHeader carries "<mode>/<nonce>" on RuntimeIconPath responses.
	RuntimeInstanceHeader    = "X-Agy-Dart-Instance"
	maxRuntimeDiscoveryPorts = 16
)

var (
	reLiveMarkerFile = lazyre.New(`^([1-9]\d{0,9})-([1-9]\d{0,4})-([a-f0-9]{32})\.live$`)
	reInstanceHeader = lazyre.New(`^(standalone|hosted)/([a-f0-9]{32})$`)
)

// DashboardInstance represents a running standalone or hosted sidecar dashboard instance.
type DashboardInstance struct {
	Mode  string
	Nonce string
}

// DashboardRuntimeInstance describes one verified running dashboard server.
type DashboardRuntimeInstance struct {
	Mode   string `json:"mode"`
	Port   int    `json:"port"`
	URL    string `json:"url"`
	Source string `json:"source,omitempty"`
}

// DashboardRuntimeReport summarizes verified runtime discovery for plugin and CLI dashboards.
type DashboardRuntimeReport struct {
	Status    string                     `json:"status"`
	Instances []DashboardRuntimeInstance `json:"instances"`
	Truncated bool                       `json:"truncated,omitempty"`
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
	port  int
	nonce string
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
			port:  port,
			nonce: m[3],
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

func verifyRuntimePort(ctx context.Context, client *http.Client, port int, owners map[string]string) *DashboardRuntimeInstance {
	probeCtx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	url := fmt.Sprintf("http://127.0.0.1:%d%s", port, RuntimeIconPath)
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	hdr := resp.Header.Get(RuntimeInstanceHeader)
	m := reInstanceHeader.FindStringSubmatch(strings.TrimSpace(hdr))
	if len(m) != 3 {
		return nil
	}
	mode := m[1]
	nonce := m[2]
	source, ok := owners[nonce]
	if !ok {
		return nil
	}
	if source == "cli" && mode != "standalone" {
		return nil
	}
	outURL := fmt.Sprintf("http://127.0.0.1:%d/", port)
	if mode == "hosted" {
		outURL = PanelEntry
	}
	inst := &DashboardRuntimeInstance{
		Mode: mode,
		Port: port,
		URL:  outURL,
	}
	if source == "cli" {
		inst.Source = "cli"
	}
	return inst
}

// InspectDashboardRuntime discovers and HTTP-verifies live dashboard instances registered
// for targetDir (plugin) and optional cliDir (CLI standalone) under home.
func InspectDashboardRuntime(ctx context.Context, targetDir, home, cliDir string) DashboardRuntimeReport {
	if ctx == nil {
		ctx = context.Background()
	}
	type rootSource struct {
		root   string
		source string
	}
	visited := make(map[string]bool)
	ports := make(map[int]map[string]string)
	unreadable := false

	for _, rs := range []rootSource{
		{root: targetDir, source: "plugin"},
		{root: cliDir, source: "cli"},
	} {
		if strings.TrimSpace(rs.root) == "" {
			continue
		}
		dir, err := runtimeRegistryDir(rs.root, home)
		if err != nil {
			if !os.IsNotExist(err) {
				unreadable = true
			}
			continue
		}
		if visited[dir] {
			continue
		}
		visited[dir] = true
		regs, err := scanLiveRegistrations(dir)
		if err != nil {
			if !os.IsNotExist(err) {
				unreadable = true
			}
			continue
		}
		for _, reg := range regs {
			if reg.stale {
				continue
			}
			if ports[reg.port] == nil {
				ports[reg.port] = make(map[string]string)
			}
			ports[reg.port][reg.nonce] = rs.source
		}
	}

	portList := make([]int, 0, len(ports))
	for p := range ports {
		portList = append(portList, p)
	}
	sort.Ints(portList)

	truncated := len(portList) > maxRuntimeDiscoveryPorts
	if truncated {
		portList = portList[:maxRuntimeDiscoveryPorts]
	}

	client := &http.Client{
		Timeout: 600 * time.Millisecond,
		Transport: &http.Transport{
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	results := make([]*DashboardRuntimeInstance, len(portList))
	var wg sync.WaitGroup
	for i, p := range portList {
		wg.Add(1)
		go func(idx, port int, owners map[string]string) {
			defer wg.Done()
			results[idx] = verifyRuntimePort(ctx, client, port, owners)
		}(i, p, ports[p])
	}
	wg.Wait()

	instances := make([]DashboardRuntimeInstance, 0, len(results))
	for _, inst := range results {
		if inst != nil {
			instances = append(instances, *inst)
		}
	}

	status := "not_detected"
	if len(instances) > 0 {
		status = "running"
	} else if len(ports) > 0 || unreadable {
		status = "unverified"
	}

	return DashboardRuntimeReport{
		Status:    status,
		Instances: instances,
		Truncated: truncated,
	}
}
