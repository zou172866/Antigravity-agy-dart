package mcpdaemon

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"agy-dart/internal/mcp"
	"agy-dart/internal/mcpipc"
)

type Options struct {
	StateDir    string
	StateKey    string
	BinaryPath  string
	Version     string
	IdleTimeout time.Duration
	ListenAddr  string
	BuildServer func(req mcpipc.HandshakeRequest) (*mcp.Server, error)
}

func ResolveIdleTimeout(rawFlag string, lookupEnv func(string) (string, bool)) time.Duration {
	if v := strings.TrimSpace(rawFlag); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= 0 {
			return d
		}
		if ms, err := strconv.Atoi(v); err == nil && ms >= 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	if lookupEnv != nil {
		if v, ok := lookupEnv("AGY_DART_MCP_DAEMON_IDLE_MS"); ok && strings.TrimSpace(v) != "" {
			if ms, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && ms >= 0 {
				return time.Duration(ms) * time.Millisecond
			}
		}
	}
	return mcpipc.DefaultIdleTimeout
}

func Serve(ctx context.Context, opts Options) error {
	if opts.BuildServer == nil {
		return errors.New("mcpdaemon: BuildServer is required")
	}
	if strings.TrimSpace(opts.StateDir) == "" {
		return errors.New("mcpdaemon: StateDir is required")
	}
	if opts.ListenAddr == "" {
		opts.ListenAddr = "127.0.0.1:0"
	} else if !mcpipc.ValidateLoopbackAddr(opts.ListenAddr) {
		return fmt.Errorf("mcpdaemon: non-loopback listen address %q", opts.ListenAddr)
	}

	stateFile, _, instLockFile := mcpipc.StatePaths(opts.StateDir, opts.StateKey)

	// Fast check before acquiring instance lock: if a healthy daemon already exists, exit cleanly.
	if existingDaemonHealthy(stateFile) {
		return nil
	}

	instLock, err := mcpipc.AcquireLock(instLockFile, 3*time.Second, -1)
	if err != nil {
		// Another daemon instance holds the lock; verify if it's healthy.
		if existingDaemonHealthy(stateFile) {
			return nil
		}
		return fmt.Errorf("mcpdaemon: acquire instance lock: %w", err)
	}
	defer instLock.Release()

	// Double-check after acquiring lock.
	if existingDaemonHealthy(stateFile) {
		return nil
	}

	token, err := generateToken()
	if err != nil {
		return fmt.Errorf("mcpdaemon: generate token: %w", err)
	}

	ln, err := net.Listen("tcp", opts.ListenAddr)
	if err != nil {
		return fmt.Errorf("mcpdaemon: listen %s: %w", opts.ListenAddr, err)
	}

	pid := os.Getpid()
	st := mcpipc.DaemonState{
		Protocol:   mcpipc.ProtocolVersion,
		Version:    opts.Version,
		BinaryPath: opts.BinaryPath,
		PID:        pid,
		Addr:       ln.Addr().String(),
		Token:      token,
		StartedAt:  time.Now().UnixMilli(),
	}
	if err := mcpipc.WriteStateAtomic(stateFile, st); err != nil {
		_ = ln.Close()
		return fmt.Errorf("mcpdaemon: write state: %w", err)
	}

	sigCtx, stopSig := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSig()
	serveCtx, cancelServe := context.WithCancel(sigCtx)
	defer cancelServe()

	var (
		activeConns      atomic.Int64
		lastActivityNano atomic.Int64
	)
	lastActivityNano.Store(time.Now().UnixNano())

	if opts.IdleTimeout > 0 {
		go func() {
			interval := min(max(opts.IdleTimeout/4, 25*time.Millisecond), 2*time.Second)
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-serveCtx.Done():
					return
				case <-ticker.C:
					if activeConns.Load() == 0 {
						idle := time.Since(time.Unix(0, lastActivityNano.Load()))
						if idle >= opts.IdleTimeout {
							cancelServe()
							return
						}
					}
				}
			}
		}()
	}

	go func() {
		<-serveCtx.Done()
		mcpipc.RemoveStateIfOwned(stateFile, pid, token)
		_ = ln.Close()
	}()

	var wg sync.WaitGroup
	for {
		conn, err := ln.Accept()
		if err != nil {
			if serveCtx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			continue
		}
		wg.Add(1)
		go func(c net.Conn) {
			defer func() {
				_ = c.Close()
				wg.Done()
			}()
			handleConn(serveCtx, c, token, opts.Version, pid, &activeConns, &lastActivityNano, cancelServe, opts.BuildServer)
		}(conn)
	}

	mcpipc.RemoveStateIfOwned(stateFile, pid, token)
	_ = ln.Close()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
	return nil
}

func handleConn(
	ctx context.Context,
	conn net.Conn,
	token, version string,
	pid int,
	activeConns *atomic.Int64,
	lastActivityNano *atomic.Int64,
	cancelServe context.CancelFunc,
	buildServer func(mcpipc.HandshakeRequest) (*mcp.Server, error),
) {
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	br := bufio.NewReaderSize(conn, 64*1024)

	var req mcpipc.HandshakeRequest
	if err := mcpipc.ReadLine(br, mcpipc.MaxHandshakeLineBytes, &req); err != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(1 * time.Second))
		_ = mcpipc.WriteLine(conn, mcpipc.HandshakeResponse{OK: false, Error: "invalid handshake"})
		return
	}

	if req.Protocol != mcpipc.ProtocolVersion || subtle.ConstantTimeCompare([]byte(req.Token), []byte(token)) != 1 {
		_ = conn.SetWriteDeadline(time.Now().Add(1 * time.Second))
		_ = mcpipc.WriteLine(conn, mcpipc.HandshakeResponse{OK: false, Error: "unauthorized"})
		return
	}

	switch ctrl := strings.ToLower(strings.TrimSpace(req.Control)); ctrl {
	case "status", "shutdown":
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = mcpipc.WriteLine(conn, mcpipc.HandshakeResponse{
			OK:          true,
			AckControl:  ctrl,
			Version:     version,
			PID:         pid,
			ActiveConns: activeConns.Load(),
		})
		if ctrl == "shutdown" && cancelServe != nil {
			cancelServe()
		}
		return
	case "":
	default:
		_ = conn.SetWriteDeadline(time.Now().Add(1 * time.Second))
		_ = mcpipc.WriteLine(conn, mcpipc.HandshakeResponse{OK: false, Error: "unknown control action"})
		return
	}

	srv, err := buildServer(req)
	if err != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(1 * time.Second))
		_ = mcpipc.WriteLine(conn, mcpipc.HandshakeResponse{OK: false, Error: err.Error()})
		return
	}

	_ = conn.SetReadDeadline(time.Time{})
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := mcpipc.WriteLine(conn, mcpipc.HandshakeResponse{
		OK:          true,
		Version:     version,
		PID:         pid,
		ActiveConns: activeConns.Load(),
	}); err != nil {
		return
	}
	_ = conn.SetWriteDeadline(time.Time{})

	activeConns.Add(1)
	lastActivityNano.Store(time.Now().UnixNano())
	defer func() {
		lastActivityNano.Store(time.Now().UnixNano())
		activeConns.Add(-1)
	}()

	srv.ServeStream(ctx, br, conn)
}

func existingDaemonHealthy(stateFile string) bool {
	st, err := mcpipc.ReadState(stateFile)
	if err != nil {
		return false
	}
	if !mcpipc.ProcessAlive(st.PID) {
		return false
	}
	c, err := net.DialTimeout("tcp", st.Addr, 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func generateToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
