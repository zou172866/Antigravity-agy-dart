package config

import (
	"os"
	"strings"
	"sync"
)

type Provider struct {
	mu      sync.Mutex
	env     Env
	path    string
	exists  bool
	mtimeNs int64
	size    int64
	snap    Snapshot
	init    bool
}

func NewProvider(env Env) *Provider {
	if env == nil {
		env = OSEnv()
	}
	return &Provider{env: env}
}

func (p *Provider) Current() Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()

	cfgPath := ConfigPath(p.env)
	st, err := os.Stat(cfgPath)
	if err != nil {
		exists := !os.IsNotExist(err)
		var errMsg string
		if exists {
			errMsg = err.Error()
		}
		if p.init && p.path == cfgPath && p.exists == exists && p.snap.ConfigError == errMsg {
			return p.snap
		}
		p.path = cfgPath
		p.exists = exists
		p.mtimeNs = -1
		p.size = -1
		p.snap = resolveSnapshot(p.env, cfgPath, nil, exists, errMsg)
		p.init = true
		return p.snap
	}

	mtimeNs := st.ModTime().UnixNano()
	size := st.Size()
	if p.init && p.path == cfgPath && p.exists && p.mtimeNs == mtimeNs && p.size == size {
		return p.snap
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		p.path = cfgPath
		p.exists = true
		p.mtimeNs = -1
		p.size = -1
		p.snap = resolveSnapshot(p.env, cfgPath, nil, true, err.Error())
		p.init = true
		return p.snap
	}

	obj, exists, parseErr := parseConfigJSON(raw)
	p.path = cfgPath
	p.exists = exists
	p.mtimeNs = mtimeNs
	p.size = size
	p.snap = resolveSnapshot(p.env, cfgPath, obj, exists, parseErr)
	p.init = true
	return p.snap
}

// CurrentForWorkspace returns the hot-reloaded effective config with the tighten-only
// repo-local config layer applied for workspaceDir.
func (p *Provider) CurrentForWorkspace(workspaceDir string) Snapshot {
	snap := p.Current()
	if strings.TrimSpace(workspaceDir) == "" {
		return snap
	}
	return ApplyWorkspaceLocal(snap, workspaceDir)
}
