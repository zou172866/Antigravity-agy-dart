package transcript

import (
	"agy-dart/internal/lazyre"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"agy-dart/internal/checkid"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

// TranscriptCheckRecord represents a verification check outcome reconstructed from transcript steps.
type TranscriptCheckRecord struct {
	Outcome             string   `json:"outcome"`
	Kind                string   `json:"kind"`
	CheckKey            string   `json:"checkKey"`
	Name                string   `json:"name"`
	Command             string   `json:"command"`
	ExitCode            *int     `json:"exitCode"`
	FirstErrorLine      string   `json:"firstErrorLine"`
	ErrorExcerpt        string   `json:"errorExcerpt"`
	MissingDetails      bool     `json:"missingDetails"`
	MissingFailureCount int      `json:"missingFailureCount"`
	SummaryHeader       string   `json:"summaryHeader,omitempty"`
	Files               []string `json:"files,omitempty"`
	EditEpoch           int      `json:"editEpoch,omitempty"`
	LaunchStep          int      `json:"launchStep,omitempty"`
	StepIndex           int      `json:"stepIndex,omitempty"`
	Seq                 int      `json:"seq"`
	At                  string   `json:"at,omitempty"`
}

// CheckStatus summarizes verification check outcomes reconstructed from a transcript.
type CheckStatus struct {
	LatestCheck        *TranscriptCheckRecord           `json:"latestCheck"`
	LatestRealFailure  *TranscriptCheckRecord           `json:"latestRealFailure"`
	UnresolvedFailures []TranscriptCheckRecord          `json:"unresolvedFailures"`
	ChecksByKind       map[string]TranscriptCheckRecord `json:"checksByKind"`
	HasConfirmedResult bool                             `json:"hasConfirmedResult"`
	UnresolvedCount    int                              `json:"unresolvedCount"`
}

// CheckFailureReceipt carries the original command metadata and turn timestamps for a failure event.
type CheckFailureReceipt struct {
	Commands   []checkid.RunCheckCommandSpec
	At         string
	NextTurnAt string
}

// CheckStatusOptions configures AnalyzeCheckStatusWithOptions / AnalyzeCheckStatusRecords.
type CheckStatusOptions struct {
	WorkspaceCwd   string
	ConversationID string
	IsTailSlice    bool
	OnCheckFailure func(rec TranscriptCheckRecord, receipt *CheckFailureReceipt)
}

var (
	txApplyEditsVerifyRE = lazyre.New(`(?i)Verify\s+\[(PASS|FAIL|TIMEOUT)([^\]]*)\]\s*`)
	txVerifyExitRE       = lazyre.New(`(?i)\bexit\s+(\d+)\b`)
	txRunChecksSummaryRE = lazyre.New(`(?i)^Checks:\s*\d+/\d+\s+passed,\s*(\d+)\s+failed`)
)

// AnalyzeCheckStatus reconstructs verification check outcomes from raw transcript steps.
func AnalyzeCheckStatus(steps []json.RawMessage, workspaceCwd string) CheckStatus {
	return AnalyzeCheckStatusWithOptions(steps, CheckStatusOptions{WorkspaceCwd: workspaceCwd})
}

// AnalyzeCheckStatusWithOptions reconstructs verification check outcomes from raw transcript steps.
func AnalyzeCheckStatusWithOptions(steps []json.RawMessage, opts CheckStatusOptions) CheckStatus {
	records := make([]StepRecord, len(steps))
	for i, raw := range steps {
		records[i] = StepRecord{Raw: raw}
	}
	return AnalyzeCheckStatusRecords(records, opts)
}

// AnalyzeCheckStatusRecords reconstructs verification check outcomes from StepRecords,
// honoring pre-truncation CompactCommandEvidence and OversizedStub markers.
func AnalyzeCheckStatusRecords(records []StepRecord, opts CheckStatusOptions) CheckStatus {
	type parsedStep struct {
		m        map[string]any
		typeName string
		isSub    bool
		ev       *CompactCommandEvidence
		stub     bool
	}
	parsed := make([]parsedStep, len(records))
	maps := make([]map[string]any, 0, len(records))
	for i, rec := range records {
		var m map[string]any
		if len(rec.Raw) > 0 && json.Unmarshal(rec.Raw, &m) == nil && m != nil {
			stub := rec.OversizedStub
			if !stub {
				stub, _ = m["_oversizedStub"].(bool)
			}
			maps = append(maps, m)
			parsed[i] = parsedStep{
				m:        m,
				typeName: strings.ToUpper(strField(m, "type")),
				ev:       rec.Evidence,
				stub:     stub,
			}
		}
	}
	ownsStep := selectContextOwnerMaps(maps, opts.IsTailSlice, strings.TrimSpace(opts.ConversationID))
	for i := range parsed {
		if parsed[i].m != nil {
			parsed[i].isSub = !ownsStep(parsed[i].m, IsContextWorker(parsed[i].m))
		}
	}

	type checkSlot struct {
		rec    TranscriptCheckRecord
		rawCmd string
		cwdKey string
		id     checkid.Identity
	}
	type pendingBgCheck struct {
		cmdStr          string
		cwdKey          string
		launchEditEpoch int
		launchStep      int
		canConverge     bool
	}
	type callInfo struct {
		rawName          string
		bareTool         string
		args             map[string]any
		cmdStr           string
		verifyCmdStr     string
		cwdKey           string
		isDaemon         bool
		isCheckCall      bool
		isRunChecks      bool
		isApplyEditsCall bool
		isManageTask     bool
		commands         []checkid.RunCheckCommandSpec
		matchedResIdx    int
	}

	slots := make(map[string]*checkSlot)
	pendingBg := make(map[string]*pendingBgCheck)
	var latestSlot *checkSlot
	seq := 0
	missingSeq := 0
	editEpoch := 0

	resolveDir := func(base, sub string) string {
		cur := base
		if sub != "" {
			if filepath.IsAbs(sub) || cur == "" {
				cur = sub
			} else {
				cur = filepath.Join(cur, sub)
			}
		}
		return cur
	}

	canSupersede := func(slot *checkSlot, epoch, stepIdx int) bool {
		if slot == nil {
			return true
		}
		if epoch > slot.rec.EditEpoch {
			return true
		}
		if epoch == slot.rec.EditEpoch && (stepIdx < 0 || stepIdx >= slot.rec.LaunchStep) {
			return true
		}
		return false
	}

	resolvePass := func(passID checkid.Identity, epoch, stepIdx int) {
		for k, slot := range slots {
			if slot.rec.Outcome != "fail" || slot.rec.MissingDetails {
				continue
			}
			if !canSupersede(slot, epoch, stepIdx) {
				continue
			}
			if checkid.DoesPassResolveFailure(passID, slot.id) {
				delete(slots, k)
			}
		}
	}

	findCoveringNewerSlot := func(taskID checkid.Identity, launchEpoch, launchStep int) bool {
		for _, slot := range slots {
			isNewer := slot.rec.EditEpoch > launchEpoch ||
				(slot.rec.EditEpoch == launchEpoch && slot.rec.LaunchStep > launchStep)
			if !isNewer {
				continue
			}
			if slot.rec.CheckKey == taskID.CheckKey {
				return true
			}
			if slot.rec.Outcome == "pass" && checkid.DoesPassResolveFailure(slot.id, taskID) {
				return true
			}
		}
		return false
	}

	recordOutcome := func(
		outcome, cwdKey, kind, name, cmd string,
		exitCode *int,
		body string,
		errDetails *CheckErrorDetails,
		recEpoch, stepIdx, launchStep int,
		at string,
		receipt *CheckFailureReceipt,
		missingDetails bool,
		missingCount int,
		summaryHeader string,
	) {
		if outcome != "pass" && outcome != "fail" && outcome != "timeout" {
			return
		}
		seq++
		cleanCmd := strings.TrimSpace(cmd)
		safeKind := kind
		if safeKind == "" {
			safeKind = checkid.ClassifyVerificationKind(cleanCmd)
		}
		safeName := formatCheckDisplayName(name, cleanCmd)
		if missingDetails && name == "" && cleanCmd == "" {
			if summaryHeader != "" {
				safeName = formatCheckDisplayName(summaryHeader, "")
			} else {
				safeName = "run_checks"
			}
		}
		if launchStep < 0 {
			launchStep = stepIdx
		}
		var id checkid.Identity
		slotKey := ""
		if missingDetails {
			missingSeq++
			slotKey = fmt.Sprintf("missing:%d", missingSeq)
			id = checkid.ExtractCheckIdentityWithCwd(safeKind, "", "run_checks", cwdKey)
		} else {
			redactedName, _ := security.Redact(name)
			redactedCmd, _ := security.Redact(cleanCmd)
			id = checkid.ExtractCheckIdentityWithCwd(safeKind, redactedName, redactedCmd, cwdKey)
			slotKey = id.CheckKey
		}

		if outcome == "timeout" {
			var tCode *int
			if exitCode != nil && *exitCode == 124 {
				c := 124
				tCode = &c
			}
			rec := TranscriptCheckRecord{
				Outcome:    "timeout",
				Kind:       safeKind,
				CheckKey:   id.CheckKey,
				Name:       safeName,
				Command:    cleanCmd,
				ExitCode:   tCode,
				EditEpoch:  recEpoch,
				LaunchStep: launchStep,
				StepIndex:  stepIdx,
				Seq:        seq,
				At:         at,
			}
			latestSlot = &checkSlot{rec: rec, rawCmd: cleanCmd, cwdKey: cwdKey, id: id}
			return
		}

		if outcome == "fail" {
			var det CheckErrorDetails
			if !missingDetails {
				if errDetails != nil {
					det = *errDetails
				} else {
					det = extractCheckErrorDetails(body)
				}
			}
			var finalCode *int
			if !missingDetails && exitCode != nil {
				c := *exitCode
				if c <= 0 {
					c = 1
				}
				finalCode = &c
			}
			mCount := 0
			if missingDetails {
				mCount = missingCount
				if mCount < 1 {
					mCount = 1
				}
			}
			redactedSummaryHeader, _ := security.Redact(strings.TrimSpace(summaryHeader))
			rec := TranscriptCheckRecord{
				Outcome:             "fail",
				Kind:                safeKind,
				CheckKey:            id.CheckKey,
				Name:                safeName,
				Command:             cleanCmd,
				ExitCode:            finalCode,
				FirstErrorLine:      det.FirstErrorLine,
				ErrorExcerpt:        det.ErrorExcerpt,
				MissingDetails:      missingDetails,
				MissingFailureCount: mCount,
				SummaryHeader:       utf8cap.Truncate(redactedSummaryHeader, 140),
				EditEpoch:           recEpoch,
				LaunchStep:          launchStep,
				StepIndex:           stepIdx,
				Seq:                 seq,
				At:                  at,
			}
			if opts.OnCheckFailure != nil {
				opts.OnCheckFailure(rec, receipt)
			}
			slot := &checkSlot{rec: rec, rawCmd: cleanCmd, cwdKey: cwdKey, id: id}
			slots[slotKey] = slot
			latestSlot = slot
			return
		}

		// outcome == "pass"
		if prev := slots[slotKey]; prev != nil && prev.rec.Outcome == "fail" && !canSupersede(prev, recEpoch, stepIdx) {
			return
		}
		resolvePass(id, recEpoch, stepIdx)
		zero := 0
		rec := TranscriptCheckRecord{
			Outcome:    "pass",
			Kind:       safeKind,
			CheckKey:   id.CheckKey,
			Name:       safeName,
			Command:    cleanCmd,
			ExitCode:   &zero,
			EditEpoch:  recEpoch,
			LaunchStep: launchStep,
			StepIndex:  stepIdx,
			Seq:        seq,
			At:         at,
		}
		slot := &checkSlot{rec: rec, rawCmd: cleanCmd, cwdKey: cwdKey, id: id}
		slots[slotKey] = slot
		if !(latestSlot != nil && latestSlot.rec.Outcome == "fail" && latestSlot.rec.StepIndex == stepIdx && stepIdx >= 0) &&
			!(latestSlot != nil && latestSlot.rec.EditEpoch > recEpoch) {
			latestSlot = slot
		}
	}

	settleBgCheck := func(taskID, outcome string, exitCode *int, bodyText string, curStepIdx int, stepAt string) {
		task, ok := pendingBg[taskID]
		if !ok {
			return
		}
		delete(pendingBg, taskID)
		if outcome == "canceled" {
			return
		}
		kind := checkid.ClassifyVerificationKind(task.cmdStr)
		name := formatCheckDisplayName("", task.cmdStr)
		redactedTaskCmd, _ := security.Redact(task.cmdStr)
		taskIDObj := checkid.ExtractCheckIdentityWithCwd(kind, name, redactedTaskCmd, task.cwdKey)
		if findCoveringNewerSlot(taskIDObj, task.launchEditEpoch, task.launchStep) {
			return
		}
		switch outcome {
		case "timeout":
			recordOutcome("timeout", task.cwdKey, kind, name, task.cmdStr, exitCode, bodyText, nil, task.launchEditEpoch, curStepIdx, task.launchStep, stepAt, nil, false, 0, "")
		case "pass":
			if !task.canConverge {
				return
			}
			recordOutcome("pass", task.cwdKey, kind, name, task.cmdStr, exitCode, bodyText, nil, task.launchEditEpoch, task.launchStep, task.launchStep, stepAt, nil, false, 0, "")
		case "fail":
			stepForZero := map[string]any{}
			if exitCode != nil {
				stepForZero["exit_code"] = *exitCode
			}
			if isZeroMatchFilterExit(task.cmdStr, bodyText, stepForZero) {
				return
			}
			recordOutcome("fail", task.cwdKey, kind, name, task.cmdStr, exitCode, bodyText, nil, task.launchEditEpoch, curStepIdx, task.launchStep, stepAt, nil, false, 0, "")
		}
	}

	buildRunCheckSpecs := func(args map[string]any, callCwd string) ([]checkid.RunCheckCommandSpec, map[string]bool) {
		if args == nil {
			return nil, nil
		}
		var rawCmds []any
		switch rc := args["commands"].(type) {
		case []any:
			rawCmds = rc
		case string:
			_ = json.Unmarshal([]byte(rc), &rawCmds)
		}
		if len(rawCmds) > 12 {
			rawCmds = rawCmds[:12]
		}
		specs := make([]checkid.RunCheckCommandSpec, 0, len(rawCmds))
		distinctDirs := make(map[string]bool)
		for idx, item := range rawCmds {
			var name, cmd, subCwd string
			switch v := item.(type) {
			case string:
				cmd = strings.TrimSpace(v)
			case map[string]any:
				name = strings.TrimSpace(strField(v, "name"))
				cmd = strings.TrimSpace(strField(v, "command"))
				subCwd = strings.TrimSpace(firstNonEmptyStr(strField(v, "Cwd"), strField(v, "cwd")))
			}
			if name == "" && cmd == "" {
				continue
			}
			if name == "" {
				name = fmt.Sprintf("check-%d", idx+1)
			}
			cDir := resolveDir(callCwd, subCwd)
			effCwd := checkid.ResolveCommandCwd(cmd, cDir, opts.WorkspaceCwd)
			ck := checkid.CheckDirectoryKey(effCwd, opts.WorkspaceCwd)
			distinctDirs[ck] = true
			specs = append(specs, checkid.RunCheckCommandSpec{
				Name:    name,
				Command: cmd,
				CwdKey:  ck,
			})
		}
		return specs, distinctDirs
	}

	defaultCwdKey := checkid.CheckDirectoryKey(opts.WorkspaceCwd, "")

	for i := 0; i < len(parsed); i++ {
		ps := parsed[i]
		if ps.m == nil {
			continue
		}
		if ps.typeName == "SYSTEM_MESSAGE" {
			if !ps.isSub && len(pendingBg) > 0 {
				msgText := strings.TrimSpace(firstNonEmptyStr(extractStepText(ps.m["content"]), extractStepText(ps.m["text"])))
				if msgText != "" {
					for _, done := range parseBackgroundTaskCompletions(msgText) {
						if _, ok := pendingBg[done.taskID]; ok {
							settleBgCheck(done.taskID, done.outcome, done.exitCode, done.body, i, extractStepCreatedAt(ps.m))
						}
					}
				}
			}
			continue
		}

		if ps.typeName != "PLANNER_RESPONSE" || ps.isSub {
			continue
		}

		var followingMaps []map[string]any
		var followingEvs []*CompactCommandEvidence
		var followingStubs []bool
		nextTurnAt := ""
		for j := i + 1; j < len(parsed); j++ {
			nxt := parsed[j]
			if nxt.m == nil {
				continue
			}
			if nxt.typeName == "PLANNER_RESPONSE" || nxt.typeName == "USER_INPUT" {
				nextTurnAt = extractStepCreatedAt(nxt.m)
				break
			}
			if nxt.typeName == "GENERIC" || nxt.typeName == "TOOL_RESULT" {
				followingMaps = append(followingMaps, nxt.m)
				followingEvs = append(followingEvs, nxt.ev)
				followingStubs = append(followingStubs, nxt.stub)
			}
		}

		rawTCs, _ := ps.m["tool_calls"].([]any)
		var calls []map[string]any
		for _, item := range rawTCs {
			if cm, ok := item.(map[string]any); ok && cm != nil {
				calls = append(calls, cm)
			}
		}
		if len(calls) == 0 {
			continue
		}

		stepCwd := firstNonEmptyStr(strField(ps.m, "cwd"), opts.WorkspaceCwd)
		pairs := indexTurnResults(calls, followingMaps, followingEvs)

		allCanceled := len(followingMaps) > 0
		for rIdx, rm := range followingMaps {
			bare := ""
			if ow := pairs.owners[rIdx]; ow >= 0 && ow < len(calls) {
				_, bare, _ = unwrapEffectiveCall(calls[ow])
			}
			if !isStepCanceledResult(rm, bare, nil) {
				allCanceled = false
				break
			}
		}
		if allCanceled {
			continue
		}

		infos := make([]callInfo, len(calls))
		for cIdx, tc := range calls {
			rawName, bare, args := unwrapEffectiveCall(tc)
			isRunChecks := bare == "run_checks" || strings.HasSuffix(bare, "_run_checks")
			isApplyEdits := bare == "apply_edits" || strings.HasSuffix(bare, "_apply_edits")
			isManageTask := bare == "manage_task" || strings.HasSuffix(bare, "_manage_task")
			cmdStr := ""
			if bare == "run_command" {
				cmdStr = extractRunCommandLine(args)
			}
			verifyCmd := ""
			if isApplyEdits {
				verifyCmd = extractApplyEditsVerifyCmd(args)
			}
			isDaemon := isTruthyArg(args["IsDaemon"]) || isTruthyArg(args["isDaemon"])
			isCheck := isCheckOrVerifyCall(tc)

			reqBaseCwd := ""
			if args != nil {
				if cmdStr != "" {
					reqBaseCwd = firstNonEmptyStr(strField(args, "Cwd"), strField(args, "cwd"))
				} else {
					reqBaseCwd = firstNonEmptyStr(strField(args, "cwd"), strField(args, "Cwd"))
				}
			}
			callBaseCwd := resolveDir(stepCwd, reqBaseCwd)

			var specs []checkid.RunCheckCommandSpec
			cwdKey := defaultCwdKey
			if isRunChecks {
				specs, _ = buildRunCheckSpecs(args, callBaseCwd)
				if len(specs) > 0 && specs[0].CwdKey != "" {
					cwdKey = specs[0].CwdKey
				}
			} else if isApplyEdits && verifyCmd != "" {
				vSub := ""
				if vm, ok := args["verify"].(map[string]any); ok {
					vSub = strings.TrimSpace(firstNonEmptyStr(strField(vm, "cwd"), strField(vm, "Cwd")))
				}
				effCwd := checkid.ResolveCommandCwd(verifyCmd, resolveDir(callBaseCwd, vSub), opts.WorkspaceCwd)
				cwdKey = checkid.CheckDirectoryKey(effCwd, opts.WorkspaceCwd)
				specs = []checkid.RunCheckCommandSpec{{Command: verifyCmd, CwdKey: cwdKey}}
			} else if cmdStr != "" {
				clauses := checkid.ResolveClauseCwds(cmdStr, callBaseCwd, opts.WorkspaceCwd)
				effCwd := checkid.ResolveCommandCwd(cmdStr, callBaseCwd, opts.WorkspaceCwd)
				if len(clauses) > 0 {
					for k := len(clauses) - 1; k >= 0; k-- {
						if clauses[k].Stage != "" && checkid.IsRealVerifyCommand(clauses[k].Stage) && clauses[k].Cwd != "" {
							effCwd = clauses[k].Cwd
							break
						}
					}
				}
				cwdKey = checkid.CheckDirectoryKey(effCwd, opts.WorkspaceCwd)
				specs = []checkid.RunCheckCommandSpec{{Command: cmdStr, CwdKey: cwdKey}}
			}

			rIdx := pairs.byCall[cIdx]
			if !isCheck && isEditToolName(bare) && rIdx >= 0 && rIdx < len(followingMaps) && !followingStubs[rIdx] {
				if !isStepFailureResult(followingMaps[rIdx], bare, nil, nil) && !isStepCanceledResult(followingMaps[rIdx], bare, nil) {
					editEpoch++
				}
			}

			infos[cIdx] = callInfo{
				rawName:          rawName,
				bareTool:         bare,
				args:             args,
				cmdStr:           cmdStr,
				verifyCmdStr:     verifyCmd,
				cwdKey:           cwdKey,
				isDaemon:         isDaemon,
				isCheckCall:      isCheck,
				isRunChecks:      isRunChecks,
				isApplyEditsCall: isApplyEdits,
				isManageTask:     isManageTask,
				commands:         specs,
				matchedResIdx:    rIdx,
			}

			if isCheck && rIdx >= 0 && rIdx < len(followingMaps) && !followingStubs[rIdx] {
				rm := followingMaps[rIdx]
				ev := followingEvs[rIdx]
				bgLaunch := false
				if ev != nil && bare == "run_command" {
					bgLaunch = ev.BgLaunch
				} else {
					bgLaunch = isStepBackgroundLaunchResult(rm, bare, nil)
				}
				if bgLaunch && !isDaemon {
					if taskID := extractBackgroundTaskIDFromLaunch(rm); taskID != "" {
						pendingBg[taskID] = &pendingBgCheck{
							cmdStr:          cmdStr,
							cwdKey:          cwdKey,
							launchEditEpoch: editEpoch,
							launchStep:      i,
							canConverge:     isConvergingVerifyCommand(cmdStr),
						}
					}
				}
			}

			if isManageTask && rIdx >= 0 && rIdx < len(followingMaps) && args != nil {
				action := strings.ToLower(firstNonEmptyStr(strField(args, "Action"), strField(args, "action")))
				taskID := firstNonEmptyStr(strField(args, "TaskId"), strField(args, "taskId"))
				if action == "kill" && taskID != "" {
					settleBgCheck(taskID, "canceled", nil, "", i, extractStepCreatedAt(ps.m))
				} else if action == "status" && taskID != "" {
					if _, exists := pendingBg[taskID]; exists {
						mtCtx := newStepScanContext(followingMaps[rIdx])
						sp := mtCtx.getSplitHeaderBody()
						ts := mtCtx.getTrustedSplit()
						bodyErr := mtCtx.getBodyHasRealError()
						hdrExit := mtCtx.getTrustedHeaderExitCode()
						if cl := classifyCheckCompletionOutcome("", mtCtx.getScanText(), sp, nil, &ts, &bodyErr, &hdrExit); cl != nil {
							settleBgCheck(taskID, cl.outcome, cl.exitCode, cl.body, i, extractStepCreatedAt(ps.m))
						}
					}
				}
			}
		}

		type pendingEvent struct {
			outcome       string
			cwdKey        string
			kind          string
			name          string
			command       string
			exitCode      *int
			body          string
			errDetails    *CheckErrorDetails
			receipt       *CheckFailureReceipt
			missing       bool
			missingCount  int
			summaryHeader string
			order         int
		}
		var events []pendingEvent
		turnAt := extractStepCreatedAt(ps.m)

		for rIdx, rm := range followingMaps {
			if followingStubs[rIdx] {
				continue
			}
			ow := pairs.owners[rIdx]
			if ow < 0 || ow >= len(infos) {
				continue
			}
			info := infos[ow]
			ev := followingEvs[rIdx]
			ctx := newStepScanContext(rm)
			canceled := isStepCanceledResult(rm, info.bareTool, ctx)
			bgLaunch := false
			if ev != nil && info.bareTool == "run_command" {
				canceled = ev.Canceled
				bgLaunch = ev.BgLaunch
			} else {
				bgLaunch = isStepBackgroundLaunchResult(rm, info.bareTool, ctx)
			}
			if canceled || bgLaunch {
				continue
			}

			rText := firstNonEmptyStr(extractStepText(rm["content"]), extractStepText(rm["output"]))
			var receipt *CheckFailureReceipt
			if opts.OnCheckFailure != nil {
				receipt = &CheckFailureReceipt{
					Commands:   info.commands,
					At:         extractStepCreatedAt(rm),
					NextTurnAt: nextTurnAt,
				}
			}

			if info.isRunChecks {
				if rText == "" {
					continue
				}
				distinctDirs := make(map[string]bool)
				for _, sp := range info.commands {
					distinctDirs[sp.CwdKey] = true
				}
				blocks := checkid.ParseRunCheckBlocks(rText, info.commands)
				if len(blocks) == 0 {
					if sm := txRunChecksSummaryRE.FindStringSubmatch(strings.TrimSpace(rText)); len(sm) == 2 {
						mc, _ := strconv.Atoi(sm[1])
						headerLine := strings.SplitN(strings.TrimSpace(rText), "\n", 2)[0]
						events = append(events, pendingEvent{
							outcome:       "fail",
							cwdKey:        info.cwdKey,
							kind:          "test",
							command:       "run_checks",
							missing:       true,
							missingCount:  mc,
							summaryHeader: headerLine,
							receipt:       receipt,
							order:         2,
						})
					}
					continue
				}
				ordered := len(blocks) == len(info.commands) && len(info.commands) > 0 && len(distinctDirs) > 1
				bound := checkid.BindCheckResults(info.commands, blocks, ordered)
				for _, b := range bound {
					kind := checkid.ClassifyVerificationKind(b.Command)
					switch b.Kind {
					case "pass":
						if !b.CwdBound {
							continue
						}
						if b.Command != "" && isNonConvergingPassCommand(b.Command) {
							continue
						}
						zero := 0
						events = append(events, pendingEvent{
							outcome:  "pass",
							cwdKey:   b.CwdKey,
							kind:     kind,
							name:     b.Name,
							command:  b.Command,
							exitCode: &zero,
							body:     b.Body,
							order:    0,
						})
					case "timeout":
						var tc *int
						if b.ExitCode != nil && *b.ExitCode == 124 {
							c := 124
							tc = &c
						}
						events = append(events, pendingEvent{
							outcome:  "timeout",
							cwdKey:   b.CwdKey,
							kind:     kind,
							name:     b.Name,
							command:  b.Command,
							exitCode: tc,
							body:     b.Body,
							order:    1,
						})
					case "fail", "error":
						if !b.CwdBound {
							events = append(events, pendingEvent{
								outcome:      "fail",
								cwdKey:       defaultCwdKey,
								kind:         kind,
								name:         b.Name,
								command:      b.Command,
								exitCode:     b.ExitCode,
								missing:      true,
								missingCount: 1,
								receipt:      receipt,
								order:        2,
							})
							continue
						}
						events = append(events, pendingEvent{
							outcome:  "fail",
							cwdKey:   b.CwdKey,
							kind:     kind,
							name:     b.Name,
							command:  b.Command,
							exitCode: b.ExitCode,
							body:     b.Body,
							receipt:  receipt,
							order:    2,
						})
					}
				}
				continue
			}

			if info.isApplyEditsCall {
				if !info.isCheckCall || info.verifyCmdStr == "" {
					continue
				}
				loc := txApplyEditsVerifyRE.FindStringSubmatchIndex(rText)
				if loc == nil {
					continue
				}
				vTag := strings.ToUpper(rText[loc[2]:loc[3]])
				vMeta := rText[loc[4]:loc[5]]
				vBody := extractApplyEditsVerifyBody(rText, loc)
				kind := checkid.ClassifyVerificationKind(info.verifyCmdStr)
				switch vTag {
				case "PASS":
					if !isNonConvergingPassCommand(info.verifyCmdStr) {
						zero := 0
						events = append(events, pendingEvent{
							outcome:  "pass",
							cwdKey:   info.cwdKey,
							kind:     kind,
							command:  info.verifyCmdStr,
							exitCode: &zero,
							body:     vBody,
							order:    0,
						})
					}
				case "TIMEOUT":
					var tc *int
					if c, ok := finiteExitCode(rm); ok && c == 124 {
						tc = &c
					}
					if hasRealCodeErrorOutput(vBody) {
						events = append(events, pendingEvent{
							outcome:  "fail",
							cwdKey:   info.cwdKey,
							kind:     kind,
							command:  info.verifyCmdStr,
							exitCode: tc,
							body:     vBody,
							receipt:  receipt,
							order:    2,
						})
					} else {
						events = append(events, pendingEvent{
							outcome:  "timeout",
							cwdKey:   info.cwdKey,
							kind:     kind,
							command:  info.verifyCmdStr,
							exitCode: tc,
							body:     vBody,
							order:    1,
						})
					}
				case "FAIL":
					var code *int
					if em := txVerifyExitRE.FindStringSubmatch(vMeta); len(em) == 2 {
						if n, err := strconv.Atoi(em[1]); err == nil && n > 0 {
							code = &n
						}
					} else if c, ok := finiteExitCode(rm); ok && c > 0 {
						code = &c
					}
					stepForZero := map[string]any{}
					if code != nil {
						stepForZero["exit_code"] = *code
					}
					if isZeroMatchFilterExit(info.verifyCmdStr, vBody, stepForZero) {
						continue
					}
					events = append(events, pendingEvent{
						outcome:  "fail",
						cwdKey:   info.cwdKey,
						kind:     kind,
						command:  info.verifyCmdStr,
						exitCode: code,
						body:     vBody,
						receipt:  receipt,
						order:    2,
					})
				}
				continue
			}

			if !info.isCheckCall || info.bareTool != "run_command" {
				continue
			}
			if isZeroMatchFilterExit(info.cmdStr, rText, rm) {
				continue
			}

			var checkCode *int
			var failed, timeoutOnly bool
			var errDetails *CheckErrorDetails
			if ev != nil {
				checkCode = ev.ExitCode
				failed = ev.Failed
				timeoutOnly = ev.TimeoutOnly
				errDetails = ev.ErrorDetails
			} else {
				checkCode = ctx.getCommandExitCode()
				timeoutOnly = isStepTimeoutOnlyResult(rm, info.bareTool, ctx, &bgLaunch)
				failed = isStepFailureResult(rm, info.bareTool, ctx, nil)
				if failed {
					d := ctx.getCommandErrorDetails()
					errDetails = &d
				}
			}

			kind := checkid.ClassifyVerificationKind(info.cmdStr)
			if failed {
				events = append(events, pendingEvent{
					outcome:    "fail",
					cwdKey:     info.cwdKey,
					kind:       kind,
					command:    info.cmdStr,
					exitCode:   checkCode,
					body:       rText,
					errDetails: errDetails,
					receipt:    receipt,
					order:      2,
				})
			} else if timeoutOnly {
				var tc *int
				if checkCode != nil && *checkCode == 124 {
					c := 124
					tc = &c
				}
				events = append(events, pendingEvent{
					outcome:  "timeout",
					cwdKey:   info.cwdKey,
					kind:     kind,
					command:  info.cmdStr,
					exitCode: tc,
					body:     rText,
					order:    1,
				})
			} else {
				statusStr := strField(rm, "status")
				pending := pendingStatusRE.MatchString(statusStr)
				completed := (checkCode != nil && *checkCode == 0) || statusStr == "SUCCESS" || strings.TrimSpace(rText) != ""
				if !pending && completed && isConvergingVerifyCommand(info.cmdStr) {
					zero := 0
					events = append(events, pendingEvent{
						outcome:  "pass",
						cwdKey:   info.cwdKey,
						kind:     kind,
						command:  info.cmdStr,
						exitCode: &zero,
						body:     rText,
						order:    0,
					})
				}
			}
		}

		if len(events) > 0 {
			sort.SliceStable(events, func(a, b int) bool {
				return events[a].order < events[b].order
			})
			for _, ev := range events {
				recordOutcome(ev.outcome, ev.cwdKey, ev.kind, ev.name, ev.command, ev.exitCode, ev.body, ev.errDetails, editEpoch, i, i, turnAt, ev.receipt, ev.missing, ev.missingCount, ev.summaryHeader)
			}
		}
	}

	previewRecord := func(rec TranscriptCheckRecord) TranscriptCheckRecord {
		cp := rec
		if cp.Command != "" {
			cp.Command = formatCheckPreviewCommand(cp.Command, cp.CheckKey)
		}
		if cp.Name != "" {
			redacted, _ := security.Redact(cp.Name)
			cp.Name = utf8cap.Truncate(redacted, 80)
		}
		if cp.CheckKey != "" {
			cp.CheckKey, _ = security.Redact(cp.CheckKey)
		}
		if cp.FirstErrorLine != "" {
			cp.FirstErrorLine, _ = security.Redact(cp.FirstErrorLine)
		}
		if cp.ErrorExcerpt != "" {
			cp.ErrorExcerpt, _ = security.Redact(cp.ErrorExcerpt)
		}
		if cp.SummaryHeader != "" {
			cp.SummaryHeader, _ = security.Redact(cp.SummaryHeader)
		}
		return cp
	}

	unresolved := make([]TranscriptCheckRecord, 0)
	checksByKind := make(map[string]TranscriptCheckRecord)
	for _, slot := range slots {
		clean := previewRecord(slot.rec)
		if slot.rec.Outcome == "fail" {
			unresolved = append(unresolved, clean)
		}
		k := slot.rec.Kind
		if k == "" {
			k = "check"
		}
		cur, exists := checksByKind[k]
		if !exists {
			checksByKind[k] = clean
		} else if clean.Outcome == "fail" && cur.Outcome != "fail" {
			checksByKind[k] = clean
		} else if clean.Outcome == cur.Outcome && clean.Seq > cur.Seq {
			checksByKind[k] = clean
		}
	}
	sort.SliceStable(unresolved, func(i, j int) bool {
		return unresolved[i].Seq > unresolved[j].Seq
	})

	var latestRealFailure *TranscriptCheckRecord
	if len(unresolved) > 0 {
		cp := unresolved[0]
		latestRealFailure = &cp
	}
	var latestCheck *TranscriptCheckRecord
	if latestSlot != nil {
		cp := previewRecord(latestSlot.rec)
		latestCheck = &cp
	}

	return CheckStatus{
		LatestCheck:        latestCheck,
		LatestRealFailure:  latestRealFailure,
		UnresolvedFailures: unresolved,
		ChecksByKind:       checksByKind,
		HasConfirmedResult: latestCheck != nil,
		UnresolvedCount:    len(unresolved),
	}
}

func stripTXHostNamespace(name string) string {
	n := strings.TrimSpace(name)
	for _, p := range []string{"default_api:", "default_api.", "mcp_agy-dart_fast_", "mcp_agy-dart_context_", "mcp__agy-dart_fast__", "mcp__agy-dart_context__"} {
		n = strings.TrimPrefix(n, p)
	}
	return n
}
