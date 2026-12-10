package devtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/memorybank"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/quota"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
)

type CacheAuditOptions struct {
	WorkspaceDir    string
	SafetyAudit     bool
	NoLive          bool
	JSON            bool
	Recent          int
	TranscriptPaths []string
}

type WorkspaceAssetStatus struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Bytes  int64  `json:"bytes,omitempty"`
	Files  int    `json:"files,omitempty"`
}

type CacheAuditLiveSummary struct {
	TranscriptsScanned int     `json:"transcriptsScanned"`
	WeightedHitRate    float64 `json:"weightedHitRate"`
	CachedTokens       int     `json:"cachedTokens"`
	UncachedTokens     int     `json:"uncachedTokens"`
	CacheCreation      int     `json:"cacheCreation"`
	CacheBusts         int     `json:"cacheBusts"`
	Compactions        int     `json:"compactions"`
}

type CacheAuditReport struct {
	ConfigPath        string                        `json:"configPath"`
	ConfigExists      bool                          `json:"configExists"`
	ConfigError       string                        `json:"configError,omitempty"`
	StablePrefixOnly  bool                          `json:"stablePrefixOnly"`
	CacheWatch        bool                          `json:"cacheWatch"`
	ToolLoading       string                        `json:"toolLoading"`
	WorkspaceDir      string                        `json:"workspaceDir"`
	RulesStatus       WorkspaceAssetStatus          `json:"rulesStatus"`
	SkillsStatus      WorkspaceAssetStatus          `json:"skillsStatus"`
	EmbeddedBundleOK  bool                          `json:"embeddedBundleOk"`
	NoLive            bool                          `json:"noLive"`
	Live              *CacheAuditLiveSummary        `json:"live,omitempty"`
	SafetyAuditResult *transcript.SafetyAuditResult `json:"safetyAudit,omitempty"`
}

func AuditCache(_ context.Context, env config.Env, opts CacheAuditOptions) (CacheAuditReport, error) {
	if env == nil {
		env = config.OSEnv()
	}
	snap := config.Load(env)

	wsDir := strings.TrimSpace(opts.WorkspaceDir)
	if wsDir == "" {
		wsDir = strings.TrimSpace(snap.DefaultCwd)
	}
	if wsDir == "" {
		wsDir = env.Cwd()
	}
	if wsDir != "" {
		if abs, err := filepath.Abs(wsDir); err == nil {
			wsDir = abs
		}
	}

	rep := CacheAuditReport{
		ConfigPath:       snap.ConfigPath,
		ConfigExists:     snap.FileExists,
		ConfigError:      snap.ConfigError,
		StablePrefixOnly: snap.StablePrefixOnly,
		CacheWatch:       snap.CacheWatch,
		ToolLoading:      snap.ToolLoading,
		WorkspaceDir:     wsDir,
		RulesStatus:      inspectRulesStatus(wsDir),
		SkillsStatus:     inspectSkillsStatus(wsDir),
		EmbeddedBundleOK: checkEmbeddedBundle(),
		NoLive:           opts.NoLive,
	}

	if !opts.NoLive {
		recent := opts.Recent
		if recent <= 0 {
			recent = 10
		}
		paths := opts.TranscriptPaths
		if len(paths) == 0 {
			paths = discoverTranscriptPaths(env, nil, recent)
		}
		var live CacheAuditLiveSummary
		var hitWeightedSum float64
		var hitDenom int
		for _, p := range paths {
			abs, err := pathutil.Resolve("", p)
			if err != nil {
				continue
			}
			diag, err := transcript.Analyze(abs, transcript.AnalyzeOptions{})
			if err != nil {
				continue
			}
			live.TranscriptsScanned++
			live.CachedTokens += diag.CachedTokensTotal
			live.UncachedTokens += diag.UncachedInputTokensTotal
			live.CacheCreation += diag.CacheCreationTokensTotal
			live.CacheBusts += diag.CacheBusts
			live.Compactions += diag.CompactionCount
			denom := diag.CachedTokensTotal + diag.UncachedInputTokensTotal
			if denom > 0 {
				hitWeightedSum += diag.WeightedHitRate * float64(denom)
				hitDenom += denom
			}
		}
		if hitDenom > 0 {
			live.WeightedHitRate = hitWeightedSum / float64(hitDenom)
		}
		rep.Live = &live

		if opts.SafetyAudit && len(snap.SafetyLogPaths) > 0 {
			var absLogs []pathutil.Abs
			for _, lp := range snap.SafetyLogPaths {
				if abs, err := pathutil.Resolve("", lp); err == nil {
					absLogs = append(absLogs, abs)
				}
			}
			if len(absLogs) > 0 {
				if sa, err := transcript.AuditSafetyLogs(absLogs, transcript.SafetyAuditOptions{}); err == nil {
					rep.SafetyAuditResult = &sa
				}
			}
		}
	}

	return rep, nil
}

func RunCacheAudit(ctx context.Context, env config.Env, opts CacheAuditOptions) (string, error) {
	rep, err := AuditCache(ctx, env, opts)
	if err != nil {
		return "", err
	}
	if opts.JSON {
		return formatJSON(rep)
	}
	return formatCacheAuditMarkdown(rep), nil
}

func inspectRulesStatus(wsDir string) WorkspaceAssetStatus {
	if wsDir == "" {
		return WorkspaceAssetStatus{Path: "rules/AGENTS.md"}
	}
	p := filepath.Join(wsDir, "rules", "AGENTS.md")
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return WorkspaceAssetStatus{Path: p, Exists: false}
	}
	return WorkspaceAssetStatus{Path: p, Exists: true, Bytes: st.Size(), Files: 1}
}

func inspectSkillsStatus(wsDir string) WorkspaceAssetStatus {
	if wsDir == "" {
		return WorkspaceAssetStatus{Path: "skills"}
	}
	dir := filepath.Join(wsDir, "skills")
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return WorkspaceAssetStatus{Path: dir, Exists: false}
	}
	var count int
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		count++
		if info, iErr := d.Info(); iErr == nil {
			total += info.Size()
		}
		return nil
	})
	return WorkspaceAssetStatus{Path: dir, Exists: true, Bytes: total, Files: count}
}

func checkEmbeddedBundle() bool {
	if _, err := fs.Stat(agydart.Bundle(), "rules/AGENTS.md"); err != nil {
		return false
	}
	if _, err := fs.Stat(agydart.Bundle(), "skills/agy-dart/SKILL.md"); err != nil {
		return false
	}
	return true
}

func formatCacheAuditMarkdown(rep CacheAuditReport) string {
	var b strings.Builder
	b.WriteString("# agy-dart Cache Audit\n\n")
	fmt.Fprintf(&b, "- **Config**: `%s` (exists=%t)\n", rep.ConfigPath, rep.ConfigExists)
	if rep.ConfigError != "" {
		fmt.Fprintf(&b, "- **Config Error**: %s\n", rep.ConfigError)
	}
	fmt.Fprintf(&b, "- **StablePrefixOnly**: %t | **CacheWatch**: %t | **ToolLoading**: `%s`\n", rep.StablePrefixOnly, rep.CacheWatch, rep.ToolLoading)
	fmt.Fprintf(&b, "- **Workspace**: `%s`\n", rep.WorkspaceDir)
	fmt.Fprintf(&b, "- **rules/AGENTS.md**: exists=%t (%d bytes)\n", rep.RulesStatus.Exists, rep.RulesStatus.Bytes)
	fmt.Fprintf(&b, "- **skills/**: exists=%t (%d files, %d bytes)\n", rep.SkillsStatus.Exists, rep.SkillsStatus.Files, rep.SkillsStatus.Bytes)
	fmt.Fprintf(&b, "- **Embedded Bundle**: ok=%t\n", rep.EmbeddedBundleOK)
	if rep.NoLive {
		b.WriteString("- **Live Scan**: skipped (`--no-live`)\n")
	} else if rep.Live != nil {
		fmt.Fprintf(&b, "- **Live Transcripts**: %d scanned | **Weighted Hit Rate**: %.1f%% | **Cache Busts**: %d | **Compactions**: %d\n",
			rep.Live.TranscriptsScanned, rep.Live.WeightedHitRate*100, rep.Live.CacheBusts, rep.Live.Compactions)
	}
	if rep.SafetyAuditResult != nil {
		fmt.Fprintf(&b, "- **Safety Audit**: status=%s | 429=%d | heavyCalls=%d | fallbackEscalations=%d\n",
			rep.SafetyAuditResult.Status, rep.SafetyAuditResult.RateLimit429Count, rep.SafetyAuditResult.HeavyCalls, rep.SafetyAuditResult.FallbackEscalationCount)
	}
	return b.String()
}

type QuotaAuditOptions struct {
	NoLive bool
	JSON   bool
}

type QuotaAuditReport struct {
	Enabled   bool           `json:"enabled"`
	Offline   bool           `json:"offline"`
	Available bool           `json:"available"`
	Status    string         `json:"status"`
	Error     string         `json:"error,omitempty"`
	Snapshot  quota.Snapshot `json:"snapshot"`
}

type readonlyQuotaStore struct {
	db *store.DB
}

func (s *readonlyQuotaStore) Load(_ context.Context) (*quota.PersistedCache, error) {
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

func (s *readonlyQuotaStore) Save(_ context.Context, _ quota.PersistedCache) error { return nil }
func (s *readonlyQuotaStore) Clear(_ context.Context) error                        { return nil }

func AuditQuota(ctx context.Context, env config.Env, opts QuotaAuditOptions) (QuotaAuditReport, error) {
	if env == nil {
		env = config.OSEnv()
	}
	snapCfg := config.Load(env)

	var cacheStore quota.CacheStore
	if snapCfg.DBPath != "" {
		if absDB, err := pathutil.Resolve(env.Cwd(), snapCfg.DBPath); err == nil {
			if st, statErr := os.Stat(string(absDB)); statErr == nil && !st.IsDir() {
				if db, openErr := store.Open(absDB, store.MustExist, store.ServerProfile); openErr == nil {
					defer func() { _ = db.Close() }()
					cacheStore = &readonlyQuotaStore{db: db}
				}
			}
		}
	}

	fetcher := quota.NewFetcher(
		quota.WithEnabled(snapCfg.QuotaWatch),
		quota.WithCacheStore(cacheStore),
	)

	var qSnap quota.Snapshot
	var fetchErr error
	if opts.NoLive {
		qSnap = fetcher.Snapshot(ctx)
	} else {
		qSnap, fetchErr = fetcher.Fetch(ctx, false)
	}

	offline := opts.NoLive || !qSnap.Available || fetchErr != nil
	errStr := qSnap.Error
	if fetchErr != nil && errStr == "" {
		errStr = fetchErr.Error()
	}

	return QuotaAuditReport{
		Enabled:   snapCfg.QuotaWatch,
		Offline:   offline,
		Available: qSnap.Available,
		Status:    qSnap.Status,
		Error:     errStr,
		Snapshot:  qSnap,
	}, nil
}

func RunQuotaAudit(ctx context.Context, env config.Env, opts QuotaAuditOptions) (string, error) {
	rep, err := AuditQuota(ctx, env, opts)
	if err != nil {
		return "", err
	}
	if opts.JSON {
		return formatJSON(rep)
	}
	return formatQuotaAuditMarkdown(rep), nil
}

func formatQuotaAuditMarkdown(rep QuotaAuditReport) string {
	var b strings.Builder
	b.WriteString("# agy-dart Quota Audit\n\n")
	fmt.Fprintf(&b, "- **QuotaWatch**: %t\n", rep.Enabled)
	fmt.Fprintf(&b, "- **Status**: %s (available=%t, offline=%t)\n", rep.Status, rep.Available, rep.Offline)
	if rep.Error != "" {
		fmt.Fprintf(&b, "- **Note**: %s\n", rep.Error)
	}
	writePool := func(name string, p *quota.Pool) {
		if p == nil {
			return
		}
		if p.FiveHour != nil {
			fmt.Fprintf(&b, "- **%s 5h**: %d%% remaining (level=%s, reset=%s)\n", name, p.FiveHour.RemainingPct, p.FiveHour.Level, p.FiveHour.ResetTime)
		}
		if p.Weekly != nil {
			fmt.Fprintf(&b, "- **%s Weekly**: %d%% remaining (level=%s, reset=%s)\n", name, p.Weekly.RemainingPct, p.Weekly.Level, p.Weekly.ResetTime)
		}
	}
	writePool("Gemini", rep.Snapshot.Gemini)
	writePool("ThirdParty", rep.Snapshot.ThirdParty)
	return b.String()
}

type MemoryAuditOptions struct {
	WorkspaceDir string
	MemoryDir    string
	Consolidate  bool
	DryRun       bool
	JSON         bool
}

type MemoryTopicReport struct {
	memorybank.TopicAudit
	AgeDays int `json:"ageDays"`
}

type MemoryAuditReport struct {
	WorkspaceDir       string                        `json:"workspaceDir"`
	MemoryRoot         string                        `json:"memoryRoot"`
	Enabled            bool                          `json:"enabled"`
	Exists             bool                          `json:"exists"`
	IndexExists        bool                          `json:"indexExists"`
	IndexRev           int                           `json:"indexRev"`
	IndexLines         int                           `json:"indexLines"`
	IndexBytes         int64                         `json:"indexBytes"`
	IndexAgeDays       int                           `json:"indexAgeDays"`
	NeedsConsolidation bool                          `json:"needsConsolidation"`
	Topics             []MemoryTopicReport           `json:"topics"`
	Consolidation      *memorybank.ConsolidateReport `json:"consolidation,omitempty"`
}

func AuditMemory(_ context.Context, env config.Env, opts MemoryAuditOptions) (MemoryAuditReport, error) {
	if env == nil {
		env = config.OSEnv()
	}
	snap := config.Load(env)

	wsDir := strings.TrimSpace(opts.WorkspaceDir)
	if wsDir == "" {
		wsDir = strings.TrimSpace(snap.DefaultCwd)
	}
	if wsDir == "" {
		wsDir = env.Cwd()
	}
	if wsDir != "" {
		if abs, err := filepath.Abs(wsDir); err == nil {
			wsDir = abs
		}
	}

	memDir := strings.TrimSpace(opts.MemoryDir)
	if memDir == "" {
		memDir = strings.TrimSpace(snap.MemoryDir)
	}
	if memDir == "" && wsDir != "" {
		memDir = filepath.Join(wsDir, ".agy-dart", "memory")
	}

	var bankOpts []memorybank.Option
	if snap.MemoryMaxIndexLines > 0 {
		bankOpts = append(bankOpts, memorybank.WithMaxIndexLines(snap.MemoryMaxIndexLines))
	}
	if snap.MemoryMaxTopicBytes > 0 {
		bankOpts = append(bankOpts, memorybank.WithMaxTopicBytes(snap.MemoryMaxTopicBytes))
	}
	bank, err := memorybank.New(memDir, bankOpts...)
	if err != nil {
		return MemoryAuditReport{}, err
	}

	var consol *memorybank.ConsolidateReport
	if opts.Consolidate {
		cRep, cErr := bank.Consolidate(opts.DryRun)
		if cErr != nil {
			return MemoryAuditReport{}, cErr
		}
		consol = &cRep
	}

	auditRep, err := bank.Audit()
	if err != nil {
		return MemoryAuditReport{}, err
	}

	_, statErr := os.Stat(string(bank.Root()))
	exists := statErr == nil

	now := time.Now()
	topics := make([]MemoryTopicReport, 0, len(auditRep.Topics))
	for _, t := range auditRep.Topics {
		ageDays := fileAgeDays(filepath.Join(string(bank.Root()), filepath.FromSlash(t.RelPath)), now)
		topics = append(topics, MemoryTopicReport{
			TopicAudit: t,
			AgeDays:    ageDays,
		})
	}

	return MemoryAuditReport{
		WorkspaceDir:       wsDir,
		MemoryRoot:         string(bank.Root()),
		Enabled:            snap.MemoryBank,
		Exists:             exists,
		IndexExists:        auditRep.IndexExists,
		IndexRev:           auditRep.IndexRev,
		IndexLines:         auditRep.IndexLines,
		IndexBytes:         auditRep.IndexBytes,
		IndexAgeDays:       fileAgeDays(filepath.Join(string(bank.Root()), memorybank.IndexFilename), now),
		NeedsConsolidation: auditRep.NeedsConsolidation,
		Topics:             topics,
		Consolidation:      consol,
	}, nil
}

func RunMemoryAudit(ctx context.Context, env config.Env, opts MemoryAuditOptions) (string, error) {
	rep, err := AuditMemory(ctx, env, opts)
	if err != nil {
		return "", err
	}
	if opts.JSON {
		return formatJSON(rep)
	}
	return formatMemoryAuditMarkdown(rep), nil
}

func fileAgeDays(p string, now time.Time) int {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	days := int(now.Sub(st.ModTime()).Hours() / 24)
	if days < 0 {
		return 0
	}
	return days
}

func formatMemoryAuditMarkdown(rep MemoryAuditReport) string {
	var b strings.Builder
	b.WriteString("# agy-dart Memory Bank Audit\n\n")
	fmt.Fprintf(&b, "- **Workspace**: `%s`\n", rep.WorkspaceDir)
	fmt.Fprintf(&b, "- **Memory Root**: `%s` (exists=%t, enabled=%t)\n", rep.MemoryRoot, rep.Exists, rep.Enabled)
	fmt.Fprintf(&b, "- **MEMORY.md**: exists=%t, rev=%d, lines=%d, bytes=%d, age=%dd\n",
		rep.IndexExists, rep.IndexRev, rep.IndexLines, rep.IndexBytes, rep.IndexAgeDays)
	fmt.Fprintf(&b, "- **Needs Consolidation**: %t\n", rep.NeedsConsolidation)
	if rep.Consolidation != nil {
		fmt.Fprintf(&b, "- **Consolidation**: dryRun=%t, changed=%t, topicsChanged=%d, removed=%d\n",
			rep.Consolidation.DryRun, rep.Consolidation.Changed, rep.Consolidation.TopicsChanged, rep.Consolidation.RemovedCount)
	}
	b.WriteString("\n| Topic | Rev | Entries | Bytes | Age (d) | Dups | OverQuota |\n")
	b.WriteString("| :--- | ---: | ---: | ---: | ---: | ---: | :--- |\n")
	for _, t := range rep.Topics {
		fmt.Fprintf(&b, "| `%s` | %d | %d | %d | %d | %d | %t |\n",
			t.Slug, t.Rev, t.EntryCount, t.Bytes, t.AgeDays, t.DuplicateEntries, t.OverQuota)
	}
	return b.String()
}

type transcriptCandidate struct {
	path  string
	mtime time.Time
}

func discoverTranscriptPaths(env config.Env, extraRoots []string, limit int) []string {
	var roots []string
	roots = append(roots, extraRoots...)
	if env != nil {
		if envDir, ok := env.Lookup("ANTIGRAVITY_GEMINI_DIR"); ok && strings.TrimSpace(envDir) != "" {
			for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
				roots = append(roots, filepath.Join(strings.TrimSpace(envDir), sub, "brain"))
			}
		}
		if home := strings.TrimSpace(env.Home()); home != "" {
			for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
				roots = append(roots, filepath.Join(home, ".gemini", sub, "brain"))
			}
		}
	}

	relChoices := [][]string{
		{".system_generated", "logs", "transcript.jsonl"},
		{".system_generated", "transcript.jsonl"},
		{"transcript.jsonl"},
		{".system_generated", "logs", "transcript_full.jsonl"},
		{".system_generated", "transcript_full.jsonl"},
		{"transcript_full.jsonl"},
	}

	seen := make(map[string]struct{})
	var candidates []transcriptCandidate

	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			convDir := filepath.Join(root, ent.Name())
			for _, segs := range relChoices {
				cand := filepath.Join(append([]string{convDir}, segs...)...)
				st, sErr := os.Stat(cand)
				if sErr != nil || st.IsDir() {
					continue
				}
				if _, dup := seen[cand]; dup {
					break
				}
				seen[cand] = struct{}{}
				candidates = append(candidates, transcriptCandidate{path: cand, mtime: st.ModTime()})
				break
			}
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].mtime.Equal(candidates[j].mtime) {
			return candidates[i].mtime.After(candidates[j].mtime)
		}
		return candidates[i].path < candidates[j].path
	})

	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}
	out := make([]string, len(candidates))
	for i, c := range candidates {
		out[i] = c.path
	}
	return out
}

// Keep errors referenced if unused in build tags.
var _ = errors.Is
