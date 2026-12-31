package sidecar

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	agydart "agy-dart"
	"agy-dart/internal/buildinfo"
	"agy-dart/internal/config"
	"agy-dart/internal/diag"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/memorybank"
	"agy-dart/internal/notify"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/quota"
	"agy-dart/internal/store"
	"agy-dart/internal/update"
	"agy-dart/internal/watchdog"
)

type Options struct {
	Installer update.InstallFunc
	Popout    bool
	Pin       bool
	Browser   string
	Host      string
	Port      int
	FocusFn   watchdog.FocusFunc

	desktopNotifier notify.Desktop
	remoteNotifier  notify.Remote
	remoteTLS       *tls.Config
}

func ResolveStandalonePort(env config.Env, popout bool) int {
	if env == nil {
		env = config.OSEnv()
	}
	if popout {
		if explicit, ok := env.Lookup("AGY_DART_DASHBOARD_PORT"); !ok || strings.TrimSpace(explicit) == "" {
			return 0
		}
	}
	for _, key := range []string{"PORT", "ANTIGRAVITY_SIDECAR_WEB_PORT"} {
		if raw, ok := env.Lookup(key); ok {
			if p, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && p >= 0 && p <= 65535 {
				return p
			}
		}
	}
	return 8765
}

func LoadHostPreload(env config.Env) []byte {
	if env == nil {
		env = config.OSEnv()
	}
	if home := env.Home(); home != "" {
		p := filepath.Join(home, ".gemini", "config", "node_modules", "sidecar_sdk", "preload.js")
		if raw, err := os.ReadFile(p); err == nil && len(raw) > 0 {
			return raw
		}
	}
	return []byte("/* sidecar preload fallback */\n")
}

func Main(ctx context.Context, stdio proc.Stdio, env config.Env, opts Options) int {
	if env == nil {
		env = config.OSEnv()
	}
	mode := DetectMode(env)
	cfgProv := config.NewProvider(env)
	snap := cfgProv.Current()

	var db *store.DB
	if rawDB := snap.EffectiveDBPath(env); rawDB != "" {
		if absDB, err := pathutil.Resolve("", rawDB); err == nil {
			if opened, err := store.Open(absDB, store.CreateIfMissing, store.ServerProfile); err == nil {
				db = opened
				defer func() { _ = db.Close() }()
			}
		}
	}

	hostClient := hostapi.New(hostapi.Options{})
	wd := watchdog.New(buildWatchdogDeps(env, cfgProv, db, hostClient, opts))
	updOpts := []update.Option{
		update.WithCurrentVersion(buildinfo.Version),
		update.WithInstaller(opts.Installer),
		update.WithStore(db),
		update.WithRequireSignature(true),
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		updOpts = append(updOpts, update.WithExecutablePath(exe))
	}
	upd := update.NewCoordinator(updOpts...)
	qOpts := []quota.Option{quota.WithEnv(os.Environ())}
	if db != nil {
		qOpts = append(qOpts, quota.WithCacheStore(&storeQuotaCache{db: db}))
	}
	qFetcher := quota.NewFetcher(qOpts...)

	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, buildinfo.Version)
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "agy-dart sidecar: page renderer: %v\n", err)
		return 1
	}

	appearanceFn := func() (store.UIAppearance, bool) {
		if db == nil {
			return store.UIAppearance{}, false
		}
		app, ok, err := store.GetMeta(db.Q, store.KeyUIAppearance())
		if err != nil || !ok {
			return store.UIAppearance{}, false
		}
		return app, true
	}

	var svc *Service
	handlerForFront := func(f Front) http.Handler {
		return NewHandler(svc.Routes(), f, assets, page, appearanceFn)
	}

	var front Front
	var listenPort int
	instMode := "standalone"
	if mode == ModeSidecarApp {
		instMode = "hosted"
	}
	dashInst, _ := NewDashboardInstance(instMode)
	if mode == ModeSidecarApp {
		uiToken, _ := env.Lookup("ANTIGRAVITY_SIDECAR_UI_TOKEN")
		portStr, _ := env.Lookup("ANTIGRAVITY_SIDECAR_WEB_PORT")
		listenPort, _ = strconv.Atoi(strings.TrimSpace(portStr))
		front, err = SidecarAppFront(strings.TrimSpace(uiToken), func() []byte {
			return LoadHostPreload(env)
		})
		if err != nil {
			_, _ = fmt.Fprintf(stdio.Err, "agy-dart sidecar: sidecar front: %v\n", err)
			return 1
		}
	} else {
		tok, err := GenerateToken()
		if err != nil {
			_, _ = fmt.Fprintf(stdio.Err, "agy-dart sidecar: generate token: %v\n", err)
			return 1
		}
		listenPort = opts.Port
		if listenPort == 0 {
			listenPort = ResolveStandalonePort(env, opts.Popout)
		}
		front = StandaloneFront(string(tok))
	}
	if dashInst != nil {
		front.AssetHeaders = dashInst.Headers
	}

	popMgr := NewPopoutManager(env, mode, "", front.Token, func(companionToken string) http.Handler {
		return handlerForFront(StandaloneFront(companionToken))
	})
	defer popMgr.Close()

	runCtx, cancelRun := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancelRun()

	svc = NewService(ServiceDeps{
		DB:       db,
		Watchdog: wd,
		Host:     hostClient,
		Update:   upd,
		Quota:    qFetcher,
		Config:   cfgProv,
		Env:      env,
		Popout:   popMgr,
		OnRestart: func() {
			cancelRun()
		},
	})

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "agy-dart sidecar: listen %s: %v\n", addr, err)
		return 1
	}
	boundPort := ln.Addr().(*net.TCPAddr).Port
	if dashInst != nil {
		dashRoot := ""
		if r, ok := env.Lookup("AGY_DART_PLUGIN_ROOT"); ok && strings.TrimSpace(r) != "" {
			dashRoot = strings.TrimSpace(r)
		} else if exePath, err := os.Executable(); err == nil && exePath != "" {
			dashRoot = filepath.Dir(filepath.Dir(exePath))
		}
		if dashRoot != "" {
			if unregister := dashInst.Register(dashRoot, boundPort, env.Home()); unregister != nil {
				defer unregister()
			}
		}
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", boundPort)
	if mode == ModeStandalone {
		popMgr.SetBaseURL(baseURL)
		_, _ = fmt.Fprintf(stdio.Out, "[agy-dart dashboard] standalone server listening at %s\n", baseURL)
	} else {
		_, _ = fmt.Fprintf(stdio.Out, "[sidecar] listening on 127.0.0.1:%d\n", boundPort)
	}

	srv := &http.Server{
		Handler:           handlerForFront(front),
		ReadHeaderTimeout: 10 * time.Second,
	}

	if disableGuard, _ := env.Lookup("AGY_DART_DISABLE_LIVENESS_GUARD"); strings.TrimSpace(disableGuard) != "1" {
		lsAddr, _ := env.Lookup("ANTIGRAVITY_LS_ADDRESS")
		if mode == ModeSidecarApp || strings.TrimSpace(lsAddr) != "" {
			guard := NewHostLivenessGuard(LivenessConfig{
				LSAddress: lsAddr,
				OnHostGone: func(_ string) {
					cancelRun()
				},
			})
			guard.Start(runCtx)
			defer guard.Stop()
		}
	}

	if exePath, err := os.Executable(); err == nil {
		pluginJSON := filepath.Join(filepath.Dir(filepath.Dir(exePath)), "plugin.json")
		WatchSelf(runCtx, exePath, pluginJSON, DefaultSelfWatchInterval, cancelRun)
	}

	go wd.Run(runCtx)
	if svc.deps.DB != nil && svc.autoUpdateAvailable() {
		go svc.runAutoUpdates(runCtx)
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	if opts.Popout && mode == ModeStandalone {
		pin := opts.Pin
		_ = popMgr.Handle(runCtx, PopoutRequest{
			Action:      "open",
			AlwaysOnTop: &pin,
			Browser:     opts.Browser,
		})
	}

	select {
	case <-runCtx.Done():
	case err := <-errCh:
		if err != nil {
			_, _ = fmt.Fprintf(stdio.Err, "agy-dart sidecar: serve: %v\n", err)
			return 1
		}
	}

	_ = DrainAndShutdown(context.Background(), srv, func() bool {
		return wd.KeepaliveBusy() || upd.Busy()
	}, DefaultShutdownDrainWait)
	return 0
}

type storeQuotaCache struct {
	db *store.DB
}

func (s *storeQuotaCache) Load(_ context.Context) (*quota.PersistedCache, error) {
	raw, ok, err := store.GetMeta(s.db.Q, store.KeyQuotaCache())
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil, err
	}
	var c quota.PersistedCache
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *storeQuotaCache) Save(_ context.Context, cache quota.PersistedCache) error {
	b, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	return store.SetMeta(s.db.Q, store.KeyQuotaCache(), string(b))
}

func (s *storeQuotaCache) Clear(_ context.Context) error {
	return store.DelMeta(s.db.Q, store.KeyQuotaCache())
}

func buildWatchdogDeps(env config.Env, cfgProv *config.Provider, db *store.DB, hostClient hostapi.Conversations, opts Options) watchdog.Deps {
	snap := cfgProv.Current()

	var logPath string
	if env != nil {
		logPath, _ = env.Lookup(diag.EnvDebugLog)
	}
	diagLog := diag.New(strings.TrimSpace(logPath))

	desktop := opts.desktopNotifier
	if desktop == nil {
		desktop = notify.NewDesktop()
	}

	remote := opts.remoteNotifier
	if remote == nil {
		events := make([]notify.EventKind, 0, len(snap.RemoteNotifyEvents))
		for _, ev := range snap.RemoteNotifyEvents {
			events = append(events, notify.EventKind(ev))
		}
		remoteCfg := notify.RemoteConfig{
			Enabled:     snap.RemoteNotifyEnabled,
			Channel:     notify.Channel(snap.RemoteNotifyChannel),
			URL:         snap.RemoteNotifyURL,
			Token:       snap.RemoteNotifyToken,
			Target:      snap.RemoteNotifyTarget,
			Events:      events,
			CooldownSec: snap.RemoteNotifyCooldownSec,
			TimeoutMs:   snap.RemoteNotifyTimeoutMs,
		}
		if opts.remoteTLS != nil {
			remote = notify.NewRemoteWithOptions(remoteCfg, snap.AllowPrivateURLs, opts.remoteTLS, nil)
		} else {
			remote = notify.NewRemote(remoteCfg, snap.AllowPrivateURLs)
		}
	}

	focusFn := opts.FocusFn
	if focusFn == nil {
		focusFn = func(ctx context.Context, req watchdog.FocusRequest) error {
			hint := strings.TrimSpace(req.ConvTitle)
			if hint == "" {
				hint = strings.TrimSpace(req.WorkspaceLabel)
			}
			if hint == "" {
				if cwd := strings.TrimSpace(req.Cwd); cwd != "" {
					base := filepath.Base(cwd)
					if base != "." && base != string(filepath.Separator) && base != "/" {
						hint = base
					}
				}
			}
			return focusWindow(ctx, hint)
		}
	}

	return watchdog.Deps{
		DB:     db,
		Config: cfgProv,
		Host:   hostClient,
		Notifiers: watchdog.Notifiers{
			Desktop: desktop,
			Remote:  remote,
		},
		Distiller: &memoryBankDistiller{
			cfgProv: cfgProv,
			db:      db,
			env:     env,
		},
		Log:     diagLog,
		FocusFn: focusFn,
	}
}

type memoryBankDistiller struct {
	cfgProv *config.Provider
	db      *store.DB
	env     config.Env
}

func (d *memoryBankDistiller) Distill(_ context.Context, convID identity.ConvID, summary string) error {
	if d == nil || d.cfgProv == nil || d.db == nil || strings.TrimSpace(summary) == "" {
		return nil
	}
	var cwd string
	if sw, ok, _ := store.GetMeta(d.db.Q, store.KeySessionWorkspace(convID)); ok {
		cwd = sw.Dir()
	}
	if cwd == "" {
		if lease, ok, _ := store.GetMeta(d.db.Q, store.KeyWatchdogLease(convID)); ok {
			cwd = lease.Cwd
		}
	}
	if cwd == "" && d.env != nil {
		cwd = d.env.Cwd()
	}
	if cwd == "" || d.env == nil {
		return nil
	}
	snap := d.cfgProv.CurrentForWorkspace(cwd)
	if !snap.MemoryBank || !snap.MemoryAutoDistill {
		return nil
	}
	bank, err := memorybank.ForWorkspace(cwd, d.env.Home(), snap.MemoryDir)
	if err != nil {
		return err
	}
	slug := "session-" + memorybank.SanitizeTopicSlug(string(convID))
	if slug == "session-" {
		slug = "session-distill"
	}
	trimmed := strings.TrimSpace(summary)
	_, err = bank.WriteTopic(slug, nil, func(cur memorybank.FileState) (string, bool, error) {
		entry := fmt.Sprintf("## Distilled Session %s\n\n%s\n", convID, trimmed)
		if strings.Contains(cur.Body, trimmed) {
			return cur.Body, false, nil
		}
		if strings.TrimSpace(cur.Body) == "" {
			return entry, true, nil
		}
		return strings.TrimRight(cur.Body, "\n") + "\n\n" + entry, true, nil
	})
	return err
}
