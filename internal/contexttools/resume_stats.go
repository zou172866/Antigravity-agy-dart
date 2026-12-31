package contexttools

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"agy-dart/internal/coexist"
	"agy-dart/internal/config"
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

type resumeActiveSkill struct {
	Path         string `json:"path"`
	LastReadStep int    `json:"lastReadStep"`
}

type resumeHotFile struct {
	Path       string `json:"path"`
	Role       string `json:"role"`
	LineRange  string `json:"lineRange,omitempty"`
	DiskStatus string `json:"diskStatus,omitempty"`
}

func (d Deps) callResume(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[resumeArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_resume): %v", err)
	}
	db, err := d.openStore()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_resume): %v", err)
	}

	a, err := d.resolveRead(ctx, c, db.Q, args.Cwd, args.SessionID, "session", false)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_resume): %v", err)
	}
	cr, sessionID, directConvID := a.root, a.target, a.owner
	own := directConvID != ""
	q := db.ForSessionReads(cr)
	if args.Seq != nil {
		ev, gErr := q.GetEventBySeq(*args.Seq, sessionID)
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

	var snapshotHashes map[string]string
	if own {
		_ = db.Update(ctx, func(tx *store.Tx) error {
			if h, hErr := tx.SnapshotHashes(sessionID); hErr == nil && len(h) > 0 {
				snapshotHashes = h
			}
			return tx.ClearSessionReads(sessionID)
		})
	}

	dbStats, _ := db.Stats(sessionID, 0)
	cp, _ := q.Checkpoint(sessionID)
	recentSources, _ := q.RecentSources(sessionID, 5)
	recentEvents, _ := q.RecentEvents(sessionID, 5)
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
	familyWorkspace := ""
	if own {
		familyWorkspace = string(cr.Logical())
	}
	rec := handoff.RecoverSession(handoff.RecoverSessionOptions{
		FamilyWorkspace:     familyWorkspace,
		ConvID:              directConvID,
		Store:               q,
		Checkpoint:          cp,
		CheckpointSessionID: string(sessionID),
		TranscriptPath:      tPath,
		BrainRoots:          d.BrainRoots,
		IncludeDefaultRoots: includeDefault,
		ConstraintDetail:    true,
	})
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

	var activeSkills []resumeActiveSkill
	var hotFiles []resumeHotFile
	var openTasks []string
	var openTasksOmitted bool
	if tPath != "" {
		wsRoot := string(cr.Logical())
		if rep, sErr := transcript.ScanActiveSegment(tPath, transcript.SegmentScanOptions{
			WorkspaceRoot:   wsRoot,
			Cwd:             wsRoot,
			MaxActiveSkills: 12,
			MaxHotFiles:     24,
		}); sErr == nil {
			openTasks = rep.OpenTasks
			openTasksOmitted = rep.OpenTasksOmitted
			probedSkills := transcript.ProbeActiveSkillsOnDisk(rep.ActiveSkills, wsRoot)
			for i, sk := range probedSkills {
				if i >= 4 {
					break
				}
				activeSkills = append(activeSkills, resumeActiveSkill{
					Path:         sk.Path,
					LastReadStep: sk.LastReadStep,
				})
			}
			probedHot := transcript.ProbeHotFilesOnDisk(rep.HotFiles, wsRoot, snapshotHashes)
			for i, hf := range probedHot {
				if i >= 6 {
					break
				}
				hotFiles = append(hotFiles, resumeHotFile{
					Path:       hf.Path,
					Role:       hf.Role,
					LineRange:  hf.LineRange(),
					DiskStatus: string(hf.DiskStatus),
				})
			}
		}
	}

	brief := handoff.BuildBrief(ctx, q, handoff.BriefOptions{
		ConversationConfirmed: &own,
		SessionID:             sessionID,
		Workspace:             string(cr.Logical()),
		TranscriptPath:        tPath,
		OpenTasks:             openTasks,
		MaxBytes:              4096,
		RecentSourcesLimit:    5,
	})

	cp = store.RedactSessionCheckpoint(rec.Checkpoint)
	if own {
		ensureUnresolvedFailuresSourceID(ctx, db, sessionID, string(cr.Logical()), &cp)
	}
	fullRules := rec.FullUserConstraints
	effOpenTasks := rec.OpenTasks
	effOpenTasksOmitted := rec.OpenTasksOmitted
	if !rec.OpenTasksResolved && len(effOpenTasks) == 0 && !effOpenTasksOmitted && len(brief.OpenTasks) > 0 {
		effOpenTasks = brief.OpenTasks
		effOpenTasksOmitted = openTasksOmitted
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
	if !own {
		fields = append(fields, stablejson.Field{Key: "readOnly", Value: true})
		rhHint = "Only indexed workspace data is available. Verify user instructions and tasks in the original conversation."
	}
	if len(fullRules) > 0 || rec.UserConstraintsOmitted {
		wsKey := rhWorkspaceKey(string(cr.Logical()))
		src := handoff.BuildInstructionSource(string(sessionID), wsKey, fullRules, rec.UserConstraintsIncomplete)
		if d.issuedInstructions != nil {
			d.issuedInstructions.Put(src, directConvID, d.now())
		}
		fields = appendInstructions(fields, src, fullRules, rec.UserConstraintsOmitted)
	}
	if len(activeSkills) > 0 {
		fields = append(fields, stablejson.Field{Key: "activeSkills", Value: activeSkills})
	}
	if len(hotFiles) > 0 {
		fields = append(fields, stablejson.Field{Key: "hotFiles", Value: hotFiles})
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
	if rec.FamilyIncomplete {
		rhHint = strings.TrimSpace(rhHint + " " + handoff.FamilyIncompleteHint)
	}
	if rhHint != "" {
		fields = append(fields, stablejson.Field{Key: "hint", Value: rhHint})
	}

	return newShedReply(fields)
}

func appendInstructions(fields stablejson.Ordered, src handoff.UserInstructionSource, rules []string, omitted bool) stablejson.Ordered {
	preview, partial := handoff.BuildInstructionPreview(rules, nil)
	if len(preview) == 0 {
		preview = rules
	}
	fields = append(fields, stablejson.Field{Key: "userConstraints", Value: preview},
		stablejson.Field{Key: "userConstraintCount", Value: len(rules)})
	if omitted || partial {
		fields = append(fields, stablejson.Field{Key: "userConstraintsOmitted", Value: true})
	}
	hint := "Pass sessionId, sourceId and ord to ctx_search. Read successive ordinals before acting."
	if src.Incomplete {
		hint += " Evidence is incomplete. Confirm missing instructions with the user."
	}
	return append(fields, stablejson.Field{Key: "userConstraintLookup", Value: stablejson.Ordered{
		{Key: "sourceId", Value: src.SourceID},
		{Key: "ord", Value: 0},
		{Key: "sessionId", Value: src.SessionID},
		{Key: "hint", Value: hint},
	}})
}

func (d Deps) callStats(ctx context.Context, c mcp.Call) mcp.Reply {
	args, err := parseArgs[statsArgs](c.Args)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_stats): %v", err)
	}
	rawSess := strings.ToLower(strings.TrimSpace(args.SessionID))
	isAggregate := rawSess == "all" || rawSess == "lifetime" || rawSess == "app"
	if isAggregate && args.Reset {
		return mcp.Errorf("Tool error (ctx_stats): cannot reset aggregate sessionId %q; use ctx_purge(scope: \"all\") instead", rawSess)
	}
	cr, confirmed, err := d.resolveCwd(ctx, c, args.Cwd, false)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_stats): %v", err)
	}
	snap := d.snapshot()
	if confirmed {
		snap = d.snapshotFor(string(cr.Logical()))
	}
	db, err := d.openStore()
	if err != nil {
		return mcp.Errorf("Tool error (ctx_stats): %v", err)
	}

	var sessionID identity.SessionID
	var sinceTs int64
	if isAggregate {
		sessionID = identity.SessionID(rawSess)
		if rawSess == "app" {
			sinceTs = d.appStartTs(db)
		}
	} else {
		sessionID, _ = d.resolveSession(c, cr, false, args.SessionID, "")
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

	s, err := db.Stats(sessionID, sinceTs)
	if err != nil {
		return mcp.Errorf("Tool error (ctx_stats): %v", err)
	}
	ghost, _ := db.GhostStats(sessionID, sinceTs)
	featureROI, _ := db.FeatureROI(sessionID, sinceTs)
	toolLoading := "fast-eager"
	if snap.SourceOf("toolLoading") != config.SourceDefault && strings.TrimSpace(snap.ToolLoading) != "" {
		toolLoading = snap.ToolLoading
	} else {
		env := d.env()
		wsDir := strings.TrimSpace(string(cr.Logical()))
		cfgDir := ""
		explicitCfg := false
		if v, ok := env.Lookup("ANTIGRAVITY_CONFIG_DIR"); ok && strings.TrimSpace(v) != "" {
			cfgDir = strings.TrimSpace(v)
			explicitCfg = true
		} else if v, ok := env.Lookup("GEMINI_CONFIG_DIR"); ok && strings.TrimSpace(v) != "" {
			cfgDir = strings.TrimSpace(v)
			explicitCfg = true
		}
		var pluginDirs []string
		if explicitCfg {
			pluginDirs = append(pluginDirs, filepath.Join(cfgDir, "plugins"))
			if wsDir != "" {
				pluginDirs = append(pluginDirs, filepath.Join(wsDir, ".agents", "plugins"))
			}
		} else {
			pluginDirs = coexist.DiscoverPluginDirs(discoverOptionsFromDeps(d, wsDir))
		}
		if detected, ok := coexist.DetectToolLoadingFromMCPConfigs(pluginDirs); ok {
			toolLoading = detected
		}
	}
	netROI, _ := db.NetROIWithOptions(sessionID, sinceTs, store.NetROIOptions{
		CurrentToolLoading: toolLoading,
	})

	report := buildStatsReport(sessionID, s, ghost, netROI)

	if uiSupported(c) {
		summary := stablejson.Ordered{
			{Key: "sessionId", Value: s.SessionID},
			{Key: "calls", Value: s.Calls},
			{Key: "totalRawBytes", Value: s.TotalRawBytes},
			{Key: "totalReturnedBytes", Value: s.TotalReturnedBytes},
			{Key: "keptOutBytes", Value: s.KeptOutBytes},
			{Key: "tokensKeptOut", Value: s.TokensKeptOut},
			{Key: "savingsPercent", Value: s.SavingsPercent},
			{Key: "netBytes", Value: s.NetBytes},
			{Key: "tokenEstimate", Value: s.TokenEstimate},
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
		netMap := map[string]any{
			"currentToolLoading":     netROI.CurrentToolLoading,
			"trackedSessions":        netROI.TrackedSessions,
			"zeroTriggerPct":         netROI.ZeroTriggerPct,
			"netTokensSingleTurn":    netROI.NetTokensSingleTurn,
			"recommendedToolLoading": netROI.RecommendedToolLoading,
		}
		if netROI.Recommendation != "" {
			netMap["recommendation"] = netROI.Recommendation
		}
		summary = append(summary, stablejson.Field{Key: "netRoi", Value: netMap})
		structured, _ := json.Marshal(map[string]any{
			"kind":       "ctx_stats",
			"stats":      s,
			"ghost":      ghost,
			"featureRoi": featureROI,
			"netRoi":     netROI,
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
		{Key: "netRoi", Value: netROI},
		{Key: "report", Value: report},
	})
}

func buildStatsReport(sessionID identity.SessionID, s store.DBStats, ghost store.GhostStatsResult, netROI store.NetROIReport) string {
	bd := s.Breakdown
	lines := []string{
		strings.Repeat("─", 80),
		fmt.Sprintf(" agy-dart context stats [session: %s]", sessionID),
		strings.Repeat("─", 80),
		fmt.Sprintf("  Total Operations:      %d (exec:%d, idx:%d, fast:%d, cli-filter:%d, dedup:%d, blocked:%d)",
			s.Calls, bd.Executions, bd.Indexes, bd.FastTools, bd.CLIFilters, bd.Dedups, bd.Interceptions),
		fmt.Sprintf("  Comparable output:     %s", formatBytes(s.TotalRawBytes)),
		fmt.Sprintf("  Tool replies:          %s (retrieved %s)", formatBytes(s.TotalReturnedBytes), formatBytes(bd.RetrievedBytes)),
		fmt.Sprintf("  Output balance:        %d B (%g%% reduction)", s.NetBytes, s.SavingsPercent),
		fmt.Sprintf("  Rough equivalent:      ~%d tokens (%s)", s.TokensKeptOut, s.TokenEstimate),
		fmt.Sprintf("  Excluded:              %d legacy calls, %s of guard hints", bd.LegacyCalls, formatBytes(bd.HintBytes)),
	}
	if ghost.TotalBlocked > 0 {
		lines = append(lines, fmt.Sprintf("  Ghost Efficiency:      %d%% (ghost recalls: %d/%d)",
			int(math.Round(ghost.EvictionEfficiency*100)), ghost.GhostRecalls, ghost.TotalBlocked))
	}
	if netROI.TrackedSessions > 0 {
		lines = append(lines, fmt.Sprintf("  Net ROI (%d sess):      %.1f%% zero-trigger, net %+d tok (1-turn), rec: %s",
			netROI.TrackedSessions, netROI.ZeroTriggerPct, netROI.NetTokensSingleTurn, netROI.RecommendedToolLoading))
		if netROI.RecommendedToolLoading == "lazy" && netROI.CurrentToolLoading != "lazy" && netROI.Recommendation != "" {
			lines = append(lines, fmt.Sprintf("  Recommendation:        %s", netROI.Recommendation))
		}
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

func ensureUnresolvedFailuresSourceID(ctx context.Context, db *store.DB, sessionID identity.SessionID, worktree string, cp *store.SessionCheckpoint) {
	if db == nil || cp == nil {
		return
	}
	for _, pair := range []struct {
		label string
		slot  *store.VerificationSlot
	}{
		{label: "lastTest:unresolvedFailures", slot: cp.LastTest},
		{label: "lastBuild:unresolvedFailures", slot: cp.LastBuild},
	} {
		slot := pair.slot
		if slot == nil || len(slot.UnresolvedFailures) == 0 {
			continue
		}
		raw, err := json.Marshal(slot.UnresolvedFailures)
		if err != nil {
			continue
		}
		if !slot.OK && len(slot.UnresolvedFailures) <= 5 && len(raw) <= 1500 {
			continue
		}
		_ = db.Update(ctx, func(tx *store.Tx) error {
			ref, iErr := tx.IndexContent(store.IndexInput{
				SessionID: sessionID,
				Worktree:  worktree,
				Agent:     "antigravity",
				Kind:      "checkpoint",
				Label:     pair.label,
				Content:   string(raw),
				Dedup:     true,
			})
			if iErr == nil && ref.SourceID != "" {
				slot.SourceID = ref.SourceID
			}
			return iErr
		})
	}
}
