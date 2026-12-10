package sidecar

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"agy-dart/internal/proc"
)

const (
	DefaultLivenessGrace     = 60 * time.Second
	DefaultPPIDInterval      = 60 * time.Second
	DefaultProbeInterval     = 300 * time.Second
	DefaultLivenessConfirm   = 2
	DefaultShutdownDrainWait = 15 * time.Second
	DefaultSelfWatchInterval = 10 * time.Second
)

type LoopbackTarget struct {
	Host      string
	Port      int
	DualStack bool
}

func ParseLoopbackTarget(lsAddress string) (LoopbackTarget, bool) {
	trimmed := strings.TrimSpace(lsAddress)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n@") {
		return LoopbackTarget{}, false
	}

	var rawHost, rawPort string
	if strings.HasPrefix(strings.ToLower(trimmed), "http://") || strings.HasPrefix(strings.ToLower(trimmed), "https://") {
		u, err := url.Parse(trimmed)
		if err != nil || u.User != nil {
			return LoopbackTarget{}, false
		}
		rawHost = u.Hostname()
		rawPort = u.Port()
	} else if strings.HasPrefix(trimmed, "[") {
		h, p, err := net.SplitHostPort(trimmed)
		if err != nil {
			return LoopbackTarget{}, false
		}
		rawHost = h
		rawPort = p
	} else {
		h, p, err := net.SplitHostPort(trimmed)
		if err != nil {
			return LoopbackTarget{}, false
		}
		rawHost = h
		rawPort = p
	}

	port, err := strconv.Atoi(rawPort)
	if err != nil || port < 1 || port > 65535 {
		return LoopbackTarget{}, false
	}

	switch strings.ToLower(rawHost) {
	case "127.0.0.1":
		return LoopbackTarget{Host: "127.0.0.1", Port: port, DualStack: false}, true
	case "localhost":
		return LoopbackTarget{Host: "127.0.0.1", Port: port, DualStack: true}, true
	case "::1", "[::1]":
		return LoopbackTarget{Host: "::1", Port: port, DualStack: false}, true
	default:
		return LoopbackTarget{}, false
	}
}

type LivenessProbeResult *bool

func boolPtr(v bool) *bool { return &v }

func DefaultIsPidAlive(pid int) *bool {
	if pid <= 1 {
		return nil
	}
	return boolPtr(proc.Alive(pid))
}

// DefaultProbePortFree probes whether a loopback port is free via exclusive bind.
// Returns false if EADDRINUSE (host alive), true if bind succeeded (host gone), or nil if indeterminate.
func DefaultProbePortFree(target LoopbackTarget) *bool {
	if target.Port < 1 || target.Port > 65535 {
		return nil
	}
	if target.DualStack {
		v4 := probeSingleBind("127.0.0.1", target.Port)
		v6 := probeSingleBind("::1", target.Port)
		if v4 == "busy" || v6 == "busy" {
			return boolPtr(false)
		}
		if v4 == "free" && v6 == "free" {
			return boolPtr(true)
		}
		if (v4 == "free" && v6 == "unsupported") || (v6 == "free" && v4 == "unsupported") {
			return boolPtr(true)
		}
		return nil
	}
	switch probeSingleBind(target.Host, target.Port) {
	case "busy":
		return boolPtr(false)
	case "free":
		return boolPtr(true)
	default:
		return nil
	}
}

func probeSingleBind(host string, port int) string {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		_ = ln.Close()
		return "free"
	}
	if errors.Is(err, syscall.EADDRINUSE) || strings.Contains(strings.ToLower(err.Error()), "address already in use") || strings.Contains(strings.ToLower(err.Error()), "only one usage of each socket address") {
		return "busy"
	}
	if errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL) {
		return "unsupported"
	}
	return "indeterminate"
}

type LivenessConfig struct {
	PPID          int
	LSAddress     string
	Grace         time.Duration
	PPIDInterval  time.Duration
	ProbeInterval time.Duration
	ConfirmCount  int
	IsPidAlive    func(pid int) *bool
	ProbePortFree func(target LoopbackTarget) *bool
	OnHostGone    func(reason string)
	Now           func() time.Time
}

type LivenessState struct {
	Started        bool
	Stopped        bool
	Triggered      bool
	TriggerReason  string
	SeenPpidAlive  bool
	SeenPortBusy   bool
	PpidMissStreak int
	PortFreeStreak int
}

type HostLivenessGuard struct {
	cfg           LivenessConfig
	target        LoopbackTarget
	hasTarget     bool
	required      int
	mu            sync.Mutex
	started       bool
	stopped       bool
	triggered     bool
	triggerReason string
	bootAt        time.Time
	seenPpidAlive bool
	seenPortBusy  bool
	ppidStreak    int
	portStreak    int
	cancel        context.CancelFunc
}

func NewHostLivenessGuard(cfg LivenessConfig) *HostLivenessGuard {
	if cfg.PPID == 0 {
		cfg.PPID = os.Getppid()
	}
	if cfg.Grace <= 0 {
		cfg.Grace = DefaultLivenessGrace
	}
	if cfg.PPIDInterval <= 0 {
		cfg.PPIDInterval = DefaultPPIDInterval
	}
	if cfg.ProbeInterval <= 0 {
		cfg.ProbeInterval = DefaultProbeInterval
	}
	req := cfg.ConfirmCount
	if req < 1 {
		req = DefaultLivenessConfirm
	}
	if cfg.IsPidAlive == nil {
		cfg.IsPidAlive = DefaultIsPidAlive
	}
	if cfg.ProbePortFree == nil {
		cfg.ProbePortFree = DefaultProbePortFree
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	target, hasTarget := ParseLoopbackTarget(cfg.LSAddress)
	return &HostLivenessGuard{
		cfg:       cfg,
		target:    target,
		hasTarget: hasTarget,
		required:  req,
	}
}

func (g *HostLivenessGuard) Start(ctx context.Context) {
	g.mu.Lock()
	if g.started || g.stopped {
		g.mu.Unlock()
		return
	}
	g.started = true
	g.bootAt = g.cfg.Now()
	childCtx, cancel := context.WithCancel(ctx)
	g.cancel = cancel
	g.mu.Unlock()

	g.CheckPPID()
	if g.hasTarget {
		g.CheckPort()
	}

	go func() {
		ppidTicker := time.NewTicker(g.cfg.PPIDInterval)
		defer ppidTicker.Stop()
		var probeTicker *time.Ticker
		var probeCh <-chan time.Time
		if g.hasTarget {
			probeTicker = time.NewTicker(g.cfg.ProbeInterval)
			defer probeTicker.Stop()
			probeCh = probeTicker.C
		}
		for {
			select {
			case <-childCtx.Done():
				return
			case <-ppidTicker.C:
				g.CheckPPID()
			case <-probeCh:
				g.CheckPort()
			}
		}
	}()
}

func (g *HostLivenessGuard) Stop() {
	g.mu.Lock()
	g.stopped = true
	cancel := g.cancel
	g.cancel = nil
	g.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (g *HostLivenessGuard) State() LivenessState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return LivenessState{
		Started:        g.started,
		Stopped:        g.stopped,
		Triggered:      g.triggered,
		TriggerReason:  g.triggerReason,
		SeenPpidAlive:  g.seenPpidAlive,
		SeenPortBusy:   g.seenPortBusy,
		PpidMissStreak: g.ppidStreak,
		PortFreeStreak: g.portStreak,
	}
}

func (g *HostLivenessGuard) CheckPPID() {
	g.mu.Lock()
	if g.stopped || g.triggered {
		g.mu.Unlock()
		return
	}
	g.mu.Unlock()

	alive := g.cfg.IsPidAlive(g.cfg.PPID)
	if alive == nil {
		return
	}

	g.mu.Lock()
	if g.stopped || g.triggered {
		g.mu.Unlock()
		return
	}
	if *alive {
		g.seenPpidAlive = true
		g.ppidStreak = 0
		g.mu.Unlock()
		return
	}
	if g.cfg.Now().Sub(g.bootAt) < g.cfg.Grace || !g.seenPpidAlive {
		g.mu.Unlock()
		return
	}
	g.ppidStreak++
	if g.ppidStreak >= g.required {
		reason := fmt.Sprintf("ppid_gone:%d", g.cfg.PPID)
		g.triggerLocked(reason)
		g.mu.Unlock()
		return
	}
	hasTarget := g.hasTarget
	g.mu.Unlock()

	if hasTarget {
		g.CheckPort()
	}
}

func (g *HostLivenessGuard) CheckPort() {
	g.mu.Lock()
	if g.stopped || g.triggered || !g.hasTarget {
		g.mu.Unlock()
		return
	}
	target := g.target
	g.mu.Unlock()

	free := g.cfg.ProbePortFree(target)
	if free == nil {
		return
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped || g.triggered {
		return
	}
	if !*free {
		g.seenPortBusy = true
		g.portStreak = 0
		return
	}
	if g.cfg.Now().Sub(g.bootAt) < g.cfg.Grace || !g.seenPortBusy {
		return
	}
	g.portStreak++
	if g.portStreak >= g.required {
		g.triggerLocked(fmt.Sprintf("ls_port_free:%d", target.Port))
	}
}

func (g *HostLivenessGuard) triggerLocked(reason string) {
	if g.triggered || g.stopped {
		return
	}
	g.triggered = true
	g.triggerReason = reason
	g.stopped = true
	cancel := g.cancel
	g.cancel = nil
	cb := g.cfg.OnHostGone
	go func() {
		if cancel != nil {
			cancel()
		}
		if cb != nil {
			cb(reason)
		}
	}()
}

type fileSig struct {
	exists bool
	mtime  int64
	size   int64
}

func statSig(p string) fileSig {
	if p == "" {
		return fileSig{}
	}
	st, err := os.Stat(p)
	if err != nil {
		return fileSig{exists: false}
	}
	return fileSig{
		exists: true,
		mtime:  st.ModTime().UnixNano(),
		size:   st.Size(),
	}
}

func WatchSelf(ctx context.Context, exePath, pluginJSONPath string, interval time.Duration, onChanged func()) {
	if interval <= 0 {
		interval = DefaultSelfWatchInterval
	}
	if exePath == "" && pluginJSONPath == "" {
		return
	}
	initExe := statSig(exePath)
	initPlugin := statSig(pluginJSONPath)

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				curExe := statSig(exePath)
				curPlugin := statSig(pluginJSONPath)
				if (exePath != "" && curExe != initExe) || (pluginJSONPath != "" && curPlugin != initPlugin) {
					if onChanged != nil {
						onChanged()
					}
					return
				}
			}
		}
	}()
}

func DrainAndShutdown(ctx context.Context, srv *http.Server, busyFn func() bool, maxWait time.Duration) error {
	if maxWait <= 0 {
		maxWait = DefaultShutdownDrainWait
	}
	deadline := time.Now().Add(maxWait)
	for busyFn != nil && busyFn() && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			break
		case <-time.After(500 * time.Millisecond):
		}
	}
	if srv == nil {
		return nil
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutCtx)
}
