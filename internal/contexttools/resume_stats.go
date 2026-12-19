package contexttools

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"

	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
)

type resumeArgs struct {
	Cwd       string `json:"cwd"`
	Seq       *int64 `json:"seq"`
	SessionID string `json:"sessionId"`
}

type statsArgs struct {
	Cwd       string `json:"cwd"`
	Reset     bool   `json:"reset"`
	SessionID string `json:"sessionId"`
}

func (d Deps) callResume(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[resumeArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_resume): %v", err)
	}
	cr, _, err := d.resolveCwd(ctx, c, args.Cwd, false)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_resume): %v", err)
	}
	sessionID, directConvID := d.resolveSession(c, cr, false, args.SessionID, "")

	db, err := d.openStore()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_resume): %v", err)
	}

	if args.Seq != nil {
		ev, gErr := db.GetEventBySeq(*args.Seq, sessionID)
		if gErr != nil {
			return mcp.Errorf("Tool error (ctx_resume): %v", gErr)
		}
		if ev == nil {
			return mcp.Errorf("Tool error (ctx_resume): Event sequence #%d not found", *args.Seq)
		}
		return newShedReply(stablejson.Ordered{
			{Key: "event", Value: ev},
		})
	}

	_ = db.Update(ctx, func(tx *store.Tx) error {
		_ = tx.InvalidateReads(sessionID, nil)
		if directConvID != "" && identity.SessionID(directConvID) != sessionID {
			_ = tx.InvalidateReads(identity.SessionID(directConvID), nil)
		}
		return nil
	})

	dbStats, _ := db.Stats(sessionID, 0)
	cp, _ := db.Checkpoint(sessionID)
	recentSources, _ := db.RecentSources(sessionID, 5)
	recentEvents, _ := db.RecentEvents(sessionID, 5)
	if recentSources == nil {
		recentSources = []store.SourceSummary{}
	}
	if recentEvents == nil {
		recentEvents = []store.EventRow{}
	}

	var tPath pathutil.Abs
	includeDefault := !d.DisableDefaultBrainRoots && os.Getenv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS") != "1"
	if directConvID != "" {
		if dir, ok := handoff.ResolveConversationBrainDir(directConvID, d.BrainRoots, includeDefault); ok {
			if p, _ := handoff.FindConversationTranscripts(dir); p != "" {
				tPath = p
			}
		} else if located, lErr := transcript.LocateTranscript(directConvID, d.BrainRoots...); lErr == nil {
			tPath = located
		}
	}
	brief := handoff.BuildBrief(ctx, db.Q, handoff.BriefOptions{
		SessionID:          sessionID,
		Workspace:          string(cr.Logical()),
		TranscriptPath:     tPath,
		MaxBytes:           4096,
		RecentSourcesLimit: 5,
	})
	rec := handoff.RecoverSession(handoff.RecoverSessionOptions{
		ConvID:              directConvID,
		Store:               db.Q,
		Checkpoint:          cp,
		CheckpointSessionID: string(sessionID),
		TranscriptPath:      tPath,
		BrainRoots:          d.BrainRoots,
		IncludeDefaultRoots: includeDefault,
		ConstraintDetail:    true,
	})
	fullRules := rec.FullUserConstraints
	if len(fullRules) == 0 && directConvID == "" {
		fullRules = brief.UserConstraints
	}
	var rhHint string
	if directConvID != "" && cr.Logical() != "" {
		rhAvail, rhIncomplete := indexReadHistory(db, directConvID, string(cr.Logical()), d.BrainRoots, includeDefault, len(rec.FullUserConstraints) > 0)
		if rhAvail || rhIncomplete {
			var parts []string
			if rhIncomplete {
				parts = append(parts, "Pre-compaction read history is incomplete. Check the original conversation for missing excerpts.")
			}
			if rhAvail {
				parts = append(parts, "Use ctx_search with a known term to recover pre-compaction file excerpts or delivered subagent reports from this session.")
			}
			rhHint = strings.Join(parts, " ")
		}
	}
	effOpenTasks := rec.OpenTasks
	effOpenTasksOmitted := rec.OpenTasksOmitted
	if !rec.OpenTasksResolved && len(effOpenTasks) == 0 && !effOpenTasksOmitted && len(brief.OpenTasks) > 0 {
		effOpenTasks = brief.OpenTasks
	}

	statsSummary := map[string]any{
		"calls":          dbStats.Calls,
		"savedBytes":     formatBytes(dbStats.KeptOutBytes),
		"savingsPercent": fmt.Sprintf("%g%%", dbStats.SavingsPercent),
		"tokensSaved":    dbStats.TokensKeptOut,
	}

	fields := stablejson.Ordered{
		{Key: "sessionId", Value: string(sessionID)},
		{Key: "stats", Value: statsSummary},
		{Key: "sessionCheckpoint", Value: &cp},
		{Key: "recentSources", Value: recentSources},
		{Key: "recentEvents", Value: recentEvents},
	}
	if len(fullRules) > 0 || rec.UserConstraintsOmitted {
		preview, previewOmitted := handoff.BuildInstructionPreview(fullRules, nil)
		omitted := previewOmitted || rec.UserConstraintsOmitted
		if len(preview) > 0 {
			fields = append(fields, stablejson.Field{Key: "userConstraints", Value: preview})
		} else {
			fields = append(fields, stablejson.Field{Key: "userConstraints", Value: fullRules})
		}
		fields = append(fields, stablejson.Field{Key: "userConstraintCount", Value: len(fullRules)})
		if omitted {
			fields = append(fields, stablejson.Field{Key: "userConstraintsOmitted", Value: true})
		}
		incomplete := rec.UserConstraintsIncomplete
		wsKey := rhWorkspaceKey(string(cr.Logical()))
		src := handoff.BuildInstructionSource(string(sessionID), wsKey, fullRules, incomplete)
		if d.issuedInstructions != nil {
			d.issuedInstructions.Put(src, directConvID, d.now())
		}
		hint := "Pass sessionId, sourceId and ord to ctx_search. Read successive ordinals before acting."
		if incomplete {
			hint += " Evidence is incomplete. Confirm missing instructions with the user."
		}
		lookup := stablejson.Ordered{
			{Key: "sourceId", Value: src.SourceID},
			{Key: "ord", Value: 0},
			{Key: "sessionId", Value: string(sessionID)},
			{Key: "hint", Value: hint},
		}
		fields = append(fields, stablejson.Field{Key: "userConstraintLookup", Value: lookup})
	}
	if len(effOpenTasks) > 0 {
		fields = append(fields, stablejson.Field{Key: "openTasks", Value: effOpenTasks})
	}
	if effOpenTasksOmitted {
		fields = append(fields, stablejson.Field{Key: "openTasksOmitted", Value: true})
	}
	if brief.Summary != "" {
		fields = append(fields, stablejson.Field{Key: "brief", Value: brief.Summary})
	}
	if rhHint != "" {
		fields = append(fields, stablejson.Field{Key: "hint", Value: rhHint})
	}

	return newShedReply(fields)
}

func (d Deps) callStats(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[statsArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_stats): %v", err)
	}
	cr, _, err := d.resolveCwd(ctx, c, args.Cwd, false)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_stats): %v", err)
	}
	sessionID, _ := d.resolveSession(c, cr, false, args.SessionID, "")

	db, err := d.openStore()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_stats): %v", err)
	}

	if args.Reset {
		if pErr := db.Update(ctx, func(tx *store.Tx) error {
			_, err := tx.Purge(store.PurgeSpec{
				Scope:     store.PurgeSession,
				SessionID: sessionID,
			})
			return err
		}); pErr != nil {
			return mcp.Errorf("Tool error (ctx_stats): %v", pErr)
		}
	}

	s, err := db.Stats(sessionID, 0)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_stats): %v", err)
	}
	ghost, _ := db.GhostStats(sessionID, 0)
	featureROI, _ := db.FeatureROI(sessionID, 0)

	report := buildStatsReport(sessionID, s, ghost)

	if uiSupported(c) {
		summary := stablejson.Ordered{
			{Key: "sessionId", Value: s.SessionID},
			{Key: "calls", Value: s.Calls},
			{Key: "totalRawBytes", Value: s.TotalRawBytes},
			{Key: "totalReturnedBytes", Value: s.TotalReturnedBytes},
			{Key: "keptOutBytes", Value: s.KeptOutBytes},
			{Key: "tokensKeptOut", Value: s.TokensKeptOut},
			{Key: "savingsPercent", Value: s.SavingsPercent},
			{Key: "uiRendered", Value: true},
		}
		if ghost.TotalBlocked > 0 {
			gMap := map[string]any{
				"totalBlocked":       ghost.TotalBlocked,
				"ghostRecalls":       ghost.GhostRecalls,
				"evictionEfficiency": ghost.EvictionEfficiency,
			}
			if ghost.Recommendation != "" {
				gMap["recommendation"] = ghost.Recommendation
			}
			summary = append(summary, stablejson.Field{Key: "ghost", Value: gMap})
		}
		structured, _ := json.Marshal(map[string]any{
			"kind":       "ctx_stats",
			"stats":      s,
			"ghost":      ghost,
			"featureRoi": featureROI,
		})
		sr := newShedReply(summary)
		sr.structured = structured
		sr.structuredKind = "ctx_stats"
		return sr
	}

	return newShedReply(stablejson.Ordered{
		{Key: "stats", Value: s},
		{Key: "ghost", Value: ghost},
		{Key: "featureRoi", Value: featureROI},
		{Key: "report", Value: report},
	})
}

func buildStatsReport(sessionID identity.SessionID, s store.DBStats, ghost store.GhostStatsResult) string {
	bd := s.Breakdown
	lines := []string{
		strings.Repeat("─", 80),
		fmt.Sprintf(" agy-dart context stats [session: %s]", sessionID),
		strings.Repeat("─", 80),
		fmt.Sprintf("  Total Operations:      %d (exec:%d, idx:%d, fast:%d, cli-filter:%d, dedup:%d, blocked:%d)",
			s.Calls, bd.Executions, bd.Indexes, bd.FastTools, bd.CLIFilters, bd.Dedups, bd.Interceptions),
		fmt.Sprintf("  Raw Data Handled:      %s", formatBytes(s.TotalRawBytes)),
		fmt.Sprintf("  Data Fed into LLM:     %s", formatBytes(s.TotalReturnedBytes)),
		fmt.Sprintf("  Tokens Kept Out:       ~%d tokens (%s)", s.TokensKeptOut, formatBytes(s.KeptOutBytes)),
		fmt.Sprintf("  Reduction Rate:        %g%% saved", s.SavingsPercent),
	}
	if ghost.TotalBlocked > 0 {
		lines = append(lines, fmt.Sprintf("  Ghost Efficiency:      %d%% (ghost recalls: %d/%d)",
			int(math.Round(ghost.EvictionEfficiency*100)), ghost.GhostRecalls, ghost.TotalBlocked))
	}
	ratio := 0.0
	if s.TotalRawBytes > 0 {
		ratio = float64(s.TotalReturnedBytes) / float64(s.TotalRawBytes)
	}
	lines = append(lines,
		"",
		fmt.Sprintf("  Without agy-dart       %s  %s", renderBar(1.0, 28), formatBytes(s.TotalRawBytes)),
		fmt.Sprintf("  With agy-dart          %s  %s", renderBar(ratio, 28), formatBytes(s.TotalReturnedBytes)),
		strings.Repeat("─", 80),
	)
	return strings.Join(lines, "\n")
}

func renderBar(ratio float64, width int) string {
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(math.Round(ratio * float64(width)))
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}
