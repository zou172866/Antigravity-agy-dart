package devtools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/transcript"
)

type BenchmarkOptions struct {
	Target          string
	Local           bool
	Recent          int
	JSON            bool
	TranscriptPaths []string
	BrainRoots      []string
}

type BenchmarkSession struct {
	Path                string  `json:"path"`
	TurnsWithUsage      int     `json:"turnsWithUsage"`
	WarmTurns           int     `json:"warmTurns"`
	CacheableTurns      int     `json:"cacheableTurns"`
	CachedTokens        int     `json:"cachedTokens"`
	UncachedInputTokens int     `json:"uncachedInputTokens"`
	CacheCreationTokens int     `json:"cacheCreationTokens"`
	WastedRefillTokens  int     `json:"wastedRefillTokens"`
	WeightedHitRate     float64 `json:"weightedHitRate"`
	CacheBusts          int     `json:"cacheBusts"`
	CompactionCount     int     `json:"compactionCount"`
	EstimatedCostUSD    float64 `json:"estimatedCostUsd"`
	EstimatedSavedUSD   float64 `json:"estimatedSavedUsd"`
}

type BenchmarkReport struct {
	Target                string             `json:"target"`
	Local                 bool               `json:"local"`
	RecentLimit           int                `json:"recentLimit"`
	SessionsScanned       int                `json:"sessionsScanned"`
	TotalTurnsWithUsage   int                `json:"totalTurnsWithUsage"`
	TotalCachedTokens     int                `json:"totalCachedTokens"`
	TotalUncachedTokens   int                `json:"totalUncachedTokens"`
	TotalCacheCreate      int                `json:"totalCacheCreationTokens"`
	TotalWastedRefill     int                `json:"totalWastedRefillTokens"`
	OverallWeightedHitPct float64            `json:"overallWeightedHitPct"`
	TotalCacheBusts       int                `json:"totalCacheBusts"`
	TotalCompactions      int                `json:"totalCompactions"`
	TotalEstimatedCostUSD float64            `json:"totalEstimatedCostUsd"`
	TotalSavedUSD         float64            `json:"totalSavedUsd"`
	Sessions              []BenchmarkSession `json:"sessions"`
}

// Benchmark scans up to opts.Recent local transcripts via internal/transcript and
// aggregates KV-cache hit rate and wasted refill tokens.
func Benchmark(_ context.Context, env config.Env, opts BenchmarkOptions) (BenchmarkReport, error) {
	if env == nil {
		env = config.OSEnv()
	}
	target := strings.TrimSpace(opts.Target)
	if target == "" {
		target = "cache"
	}
	recent := opts.Recent
	if recent <= 0 {
		recent = 10
	}

	paths := opts.TranscriptPaths
	if len(paths) == 0 {
		paths = discoverTranscriptPaths(env, opts.BrainRoots, recent)
	} else if len(paths) > recent {
		paths = paths[:recent]
	}

	rep := BenchmarkReport{
		Target:      target,
		Local:       opts.Local,
		RecentLimit: recent,
		Sessions:    make([]BenchmarkSession, 0, len(paths)),
	}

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

		wasted := diag.UncachedInputTokensTotal + diag.CacheCreationTokensTotal
		sess := BenchmarkSession{
			Path:                filepath.ToSlash(p),
			TurnsWithUsage:      diag.TurnsWithUsage,
			WarmTurns:           diag.WarmTurns,
			CacheableTurns:      diag.CacheableTurns,
			CachedTokens:        diag.CachedTokensTotal,
			UncachedInputTokens: diag.UncachedInputTokensTotal,
			CacheCreationTokens: diag.CacheCreationTokensTotal,
			WastedRefillTokens:  wasted,
			WeightedHitRate:     diag.WeightedHitRate,
			CacheBusts:          diag.CacheBusts,
			CompactionCount:     diag.CompactionCount,
			EstimatedCostUSD:    diag.EstimatedCostUSD,
			EstimatedSavedUSD:   diag.EstimatedSavedUSD,
		}
		rep.Sessions = append(rep.Sessions, sess)
		rep.SessionsScanned++
		rep.TotalTurnsWithUsage += diag.TurnsWithUsage
		rep.TotalCachedTokens += diag.CachedTokensTotal
		rep.TotalUncachedTokens += diag.UncachedInputTokensTotal
		rep.TotalCacheCreate += diag.CacheCreationTokensTotal
		rep.TotalWastedRefill += wasted
		rep.TotalCacheBusts += diag.CacheBusts
		rep.TotalCompactions += diag.CompactionCount
		rep.TotalEstimatedCostUSD += diag.EstimatedCostUSD
		rep.TotalSavedUSD += diag.EstimatedSavedUSD

		denom := diag.CachedTokensTotal + diag.UncachedInputTokensTotal
		if denom > 0 {
			hitWeightedSum += diag.WeightedHitRate * float64(denom)
			hitDenom += denom
		}
	}

	if hitDenom > 0 {
		rep.OverallWeightedHitPct = (hitWeightedSum / float64(hitDenom)) * 100
	}

	return rep, nil
}

// RunBenchmark formats the benchmark report as JSON or Markdown.
func RunBenchmark(ctx context.Context, env config.Env, opts BenchmarkOptions) (string, error) {
	rep, err := Benchmark(ctx, env, opts)
	if err != nil {
		return "", err
	}
	if opts.JSON {
		return formatJSON(rep)
	}
	return formatBenchmarkMarkdown(rep), nil
}

func formatBenchmarkMarkdown(rep BenchmarkReport) string {
	var b strings.Builder
	b.WriteString("# agy-dart KV-Cache Benchmark\n\n")
	fmt.Fprintf(&b, "- **Sessions Scanned**: %d (limit=%d)\n", rep.SessionsScanned, rep.RecentLimit)
	if rep.SessionsScanned == 0 {
		b.WriteString("- **Summary**: 0 transcripts found.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "- **Overall Weighted Hit Rate**: %.1f%%\n", rep.OverallWeightedHitPct)
	fmt.Fprintf(&b, "- **Cached Tokens**: %d | **Wasted Refill Tokens**: %d (uncached=%d, cacheCreate=%d)\n",
		rep.TotalCachedTokens, rep.TotalWastedRefill, rep.TotalUncachedTokens, rep.TotalCacheCreate)
	fmt.Fprintf(&b, "- **Cache Busts**: %d | **Compactions**: %d\n", rep.TotalCacheBusts, rep.TotalCompactions)
	fmt.Fprintf(&b, "- **Estimated Cost**: $%.4f (saved $%.4f)\n\n", rep.TotalEstimatedCostUSD, rep.TotalSavedUSD)

	b.WriteString("| Session | Turns | Hit Rate | Cached | Wasted Refill | Busts |\n")
	b.WriteString("| :--- | ---: | ---: | ---: | ---: | ---: |\n")
	for _, s := range rep.Sessions {
		fmt.Fprintf(&b, "| `%s` | %d | %.1f%% | %d | %d | %d |\n",
			filepath.Base(s.Path), s.TurnsWithUsage, s.WeightedHitRate*100, s.CachedTokens, s.WastedRefillTokens, s.CacheBusts)
	}
	return b.String()
}
