package fasttools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

func TestBatchSearchColdCachePostReadStatRace(t *testing.T) {
	t.Run("external_write_between_cold_read_and_fit", func(t *testing.T) {
		wsDir := t.TempDir()
		filePath := filepath.Join(wsDir, "a.txt")
		if err := os.WriteFile(filePath, []byte("COLD_RACE_V1\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		deps := Deps{
			Workspace: workspace.NewResolver(nil, nil),
			Cache:     NewSearchCache(),
		}
		rawArgs, err := json.Marshal(map[string]any{
			"cwd": wsDir,
			"queries": []map[string]any{
				{"type": "text", "pattern": "COLD_RACE_"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		call := mcp.Call{Args: rawArgs}

		reply1 := runBatchSearch(context.Background(), deps, call)

		if err := os.WriteFile(filePath, []byte("COLD_RACE_V2_UPDATED\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		_ = reply1.Fit(utf8cap.Budget(8500))

		reply2 := runBatchSearch(context.Background(), deps, call)
		payload2 := reply2.Fit(utf8cap.Budget(8500))
		if strings.Contains(payload2.Text, "COLD_RACE_V1") || !strings.Contains(payload2.Text, "COLD_RACE_V2_UPDATED") {
			t.Fatalf("stale ColdSearch cache entry served after concurrent write:\n%s", payload2.Text)
		}
	})

	t.Run("stealth_apply_edits_between_cold_read_and_fit", func(t *testing.T) {
		wsDir := t.TempDir()
		filePath := filepath.Join(wsDir, "a.txt")
		if err := os.WriteFile(filePath, []byte("COLD_STEALTH_V1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		beforeStat, err := os.Stat(filePath)
		if err != nil {
			t.Fatal(err)
		}

		deps := Deps{
			Workspace: workspace.NewResolver(nil, nil),
			Cache:     NewSearchCache(),
		}
		searchArgs, err := json.Marshal(map[string]any{
			"cwd": wsDir,
			"queries": []map[string]any{
				{"type": "text", "pattern": "COLD_STEALTH_"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		searchCall := mcp.Call{Args: searchArgs}

		reply1 := runBatchSearch(context.Background(), deps, searchCall)

		editArgs, err := json.Marshal(map[string]any{
			"cwd": wsDir,
			"edits": []map[string]any{{
				"path": "a.txt",
				"hunks": []map[string]any{{
					"target":      "COLD_STEALTH_V1",
					"replacement": "COLD_STEALTH_V2",
				}},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		editPayload := runApplyEdits(context.Background(), deps, mcp.Call{Args: editArgs}).Fit(utf8cap.Budget(8500))
		if editPayload.IsError {
			t.Fatalf("apply_edits failed: %s", editPayload.Text)
		}
		if err := os.Chtimes(filePath, beforeStat.ModTime(), beforeStat.ModTime()); err != nil {
			t.Fatal(err)
		}

		_ = reply1.Fit(utf8cap.Budget(8500))

		reply2 := runBatchSearch(context.Background(), deps, searchCall)
		payload2 := reply2.Fit(utf8cap.Budget(8500))
		if strings.Contains(payload2.Text, "COLD_STEALTH_V1") || !strings.Contains(payload2.Text, "COLD_STEALTH_V2") {
			t.Fatalf("stale ColdSearch cache entry served after stealth apply_edits:\n%s", payload2.Text)
		}
	})

	t.Run("cold_cache_isolated_across_pool_build_and_eviction", func(t *testing.T) {
		wsDir := t.TempDir()
		filePath := filepath.Join(wsDir, "a.txt")
		if err := os.WriteFile(filePath, []byte("COLD_POOL_V1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		beforeStat, err := os.Stat(filePath)
		if err != nil {
			t.Fatal(err)
		}
		sibDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(sibDir, "s.txt"), []byte("sib\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		res := workspace.NewResolver(nil, nil)
		root1, _, err := res.Root(context.Background(), wsDir, nil)
		if err != nil {
			t.Fatal(err)
		}
		rootSib, _, err := res.Root(context.Background(), sibDir, nil)
		if err != nil {
			t.Fatal(err)
		}

		pool := index.NewPool(1, index.DefaultFullBudgetBytes)
		deps := Deps{
			Workspace: res,
			Pool:      pool,
			Cache:     NewSearchCache(),
		}
		searchArgs, err := json.Marshal(map[string]any{
			"cwd": wsDir,
			"queries": []map[string]any{
				{"type": "text", "pattern": "COLD_POOL_"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		searchCall := mcp.Call{Args: searchArgs}

		// Prime and evict once so no EnsureAsync flight is active before V1 search.
		if _, err := pool.GetOrBuild(root1.Real()); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.GetOrBuild(rootSib.Real()); err != nil {
			t.Fatal(err)
		}

		// ColdSearch reads V1 while ws == nil (rev=2).
		reply1 := runBatchSearch(context.Background(), deps, searchCall)
		_ = reply1.Fit(utf8cap.Budget(8500))

		// Settle any EnsureAsync triggered by reply1 and evict again before writing V2.
		if _, err := pool.GetOrBuild(root1.Real()); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.GetOrBuild(rootSib.Real()); err != nil {
			t.Fatal(err)
		}

		// Stealth external write, then build into Pool (which sees V2) and evict via sibling.
		if err := os.WriteFile(filePath, []byte("COLD_POOL_V2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filePath, beforeStat.ModTime(), beforeStat.ModTime()); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.GetOrBuild(root1.Real()); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.GetOrBuild(rootSib.Real()); err != nil {
			t.Fatal(err)
		}
		if pool.Get(root1.Real()) != nil {
			t.Fatal("expected wsDir to be evicted from 1-slot pool")
		}

		reply2 := runBatchSearch(context.Background(), deps, searchCall)
		payload2 := reply2.Fit(utf8cap.Budget(8500))
		if strings.Contains(payload2.Text, "COLD_POOL_V1") || !strings.Contains(payload2.Text, "COLD_POOL_V2") {
			t.Fatalf("stale pre-build ColdSearch cache entry served after Pool build and eviction:\n%s", payload2.Text)
		}
	})
}
