package sidecar

import (
	"fmt"
	"strings"

	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/store"
)

const compactCommandMaxRunes = 600

func buildHandoffAnchors(
	brief handoff.Brief,
	confirmedConv bool,
	responseConvID string,
	sess identity.SessionID,
	sampledAt string,
) *handoff.PromptAnchors {
	if !confirmedConv {
		return &handoff.PromptAnchors{
			Confirmed: false,
			SampledAt: sampledAt,
		}
	}

	cp := store.RedactSessionCheckpoint(brief.Checkpoint)
	a := &handoff.PromptAnchors{
		Confirmed:        true,
		ConversationID:   responseConvID,
		SessionID:        string(sess),
		Workspace:        brief.Workspace,
		Branch:           brief.Branch,
		SampledAt:        sampledAt,
		NextTasks:        brief.OpenTasks,
		ModifiedFiles:    cp.ModifiedFiles,
		ResumeSameWindow: "ctx_resume({})",
	}
	if modCount := max(cp.ModifiedFileCount, len(cp.ModifiedFiles)); modCount > 0 {
		a.ModifiedFileCount = &modCount
	}
	if sid := string(sess); sid != "" && sid != "default" {
		a.ResumeCrossWindow = fmt.Sprintf("ctx_resume({\"sessionId\":%q})", sid)
	}

	appendSlot := func(kind string, slot *store.VerificationSlot) {
		if slot == nil {
			return
		}
		totalUnresolved := effectiveUnresolvedCount(slot)
		if slot.OK {
			a.PassingChecks = append(a.PassingChecks, handoff.PromptCheck{
				Kind:     kind,
				Command:  slot.Command,
				Summary:  slot.Summary,
				SourceID: slot.SourceID,
			})
			if totalUnresolved == 0 {
				return
			}
			omitted := max(0, totalUnresolved-len(slot.UnresolvedFailures))
			if len(slot.UnresolvedFailures) > 0 {
				badge := formatUnresolvedAnchorBadge(totalUnresolved, omitted)
				for i, f := range slot.UnresolvedFailures {
					fk := f.Kind
					if fk == "" {
						fk = kind
					}
					firstErr := firstNonEmptyLine(f.FailureExcerpt)
					summary := f.Summary
					if i == 0 {
						firstErr, summary = attachAnchorBadge(firstErr, summary, badge)
					}
					a.FailingChecks = append(a.FailingChecks, handoff.PromptCheck{
						Kind:           fk,
						Command:        f.Command,
						FirstErrorLine: firstErr,
						Summary:        summary,
						SourceID:       f.SourceID,
					})
				}
				return
			}
			srcID := slot.SourceID
			if slot.PreviousFailure != nil && slot.PreviousFailure.SourceID != "" {
				srcID = slot.PreviousFailure.SourceID
			}
			a.FailingChecks = append(a.FailingChecks, handoff.PromptCheck{
				Kind:     kind,
				Summary:  fmt.Sprintf("%d unresolved failure(s) omitted; recover via ctx_resume", totalUnresolved),
				SourceID: srcID,
			})
			return
		}

		slotInFailures := false
		for _, f := range slot.UnresolvedFailures {
			if slotMatchesFailure(slot, f) {
				slotInFailures = true
				break
			}
		}
		shownCount := 1
		if len(slot.UnresolvedFailures) > 0 {
			shownCount = len(slot.UnresolvedFailures)
			if !slotInFailures {
				shownCount++
			}
		}
		effectiveTotal := max(totalUnresolved, shownCount)
		omitted := max(0, effectiveTotal-shownCount)
		badge := ""
		if effectiveTotal > 1 || omitted > 0 {
			badge = formatUnresolvedAnchorBadge(effectiveTotal, omitted)
		}
		badged := false
		pushFail := func(fk, cmd, excerpt, summary, srcID string) {
			firstErr := firstNonEmptyLine(excerpt)
			if !badged && badge != "" {
				firstErr, summary = attachAnchorBadge(firstErr, summary, badge)
				badged = true
			}
			a.FailingChecks = append(a.FailingChecks, handoff.PromptCheck{
				Kind:           fk,
				Command:        cmd,
				FirstErrorLine: firstErr,
				Summary:        summary,
				SourceID:       srcID,
			})
		}

		if len(slot.UnresolvedFailures) == 0 || !slotInFailures {
			pushFail(kind, slot.Command, slot.FailureExcerpt, slot.Summary, slot.SourceID)
		}
		for _, f := range slot.UnresolvedFailures {
			fk := f.Kind
			if fk == "" {
				fk = kind
			}
			pushFail(fk, f.Command, f.FailureExcerpt, f.Summary, f.SourceID)
		}
	}
	appendSlot("test", cp.LastTest)
	appendSlot("build", cp.LastBuild)

	if len(brief.RecentSources) > 0 {
		a.RecentSources = make([]handoff.PromptSource, 0, len(brief.RecentSources))
		for _, src := range brief.RecentSources {
			a.RecentSources = append(a.RecentSources, handoff.PromptSource{
				ID:    src.ID,
				Label: src.Label,
			})
		}
	}
	if sc := brief.StallContext; sc != nil && (sc.Severity != "" || sc.Phase != "" || sc.CauseLabel != "" || sc.CauseID != "") {
		parts := make([]string, 0, 3)
		if sc.Severity != "" {
			parts = append(parts, strings.ToUpper(sc.Severity))
		}
		if sc.Phase != "" {
			parts = append(parts, sc.Phase)
		}
		if sc.CauseLabel != "" {
			parts = append(parts, sc.CauseLabel)
		} else if sc.CauseID != "" {
			parts = append(parts, sc.CauseID)
		}
		a.StallSummary = strings.Join(parts, " · ")
	}
	return a
}

func effectiveUnresolvedCount(slot *store.VerificationSlot) int {
	if slot == nil {
		return 0
	}
	return max(slot.UnresolvedCount, len(slot.UnresolvedFailures)+max(0, slot.UnresolvedFailuresOmitted))
}

func slotMatchesFailure(slot *store.VerificationSlot, f store.UnresolvedFailure) bool {
	if slot == nil {
		return false
	}
	if slot.CheckKey != "" && f.CheckKey != "" {
		return slot.CheckKey == f.CheckKey
	}
	if slot.Command != "" && f.Command != "" {
		return strings.TrimSpace(slot.Command) == strings.TrimSpace(f.Command)
	}
	return false
}

func formatUnresolvedAnchorBadge(total, omitted int) string {
	if omitted > 0 {
		return fmt.Sprintf("%d unresolved; +%d more unresolved; recover via ctx_resume", total, omitted)
	}
	return fmt.Sprintf("%d unresolved", total)
}

func attachAnchorBadge(firstErr, summary, badge string) (string, string) {
	if badge == "" {
		return firstErr, summary
	}
	if firstErr != "" {
		return fmt.Sprintf("%s (%s)", firstErr, badge), summary
	}
	if summary != "" {
		return "", fmt.Sprintf("%s (%s)", summary, badge)
	}
	return "", badge
}

func formatCompactUnresolved(count int, failures []store.UnresolvedFailure, isEn bool) string {
	if len(failures) > 0 {
		f := failures[0]
		cmd := flattenCompactRunes(f.Command, 48)
		errLine := flattenCompactRunes(firstNonEmptyLine(f.FailureExcerpt), 72)
		if errLine == "" {
			errLine = flattenCompactRunes(f.Summary, 72)
		}
		detail := cmd
		if cmd != "" && errLine != "" {
			detail = cmd + ": " + errLine
		} else if errLine != "" {
			detail = errLine
		}
		if detail != "" {
			if count > 1 {
				if isEn {
					return fmt.Sprintf("%d unresolved (%s; +%d more)", count, detail, count-1)
				}
				return fmt.Sprintf("%d 项未解决（%s；另 %d 项）", count, detail, count-1)
			}
			if isEn {
				return fmt.Sprintf("%d unresolved (%s)", count, detail)
			}
			return fmt.Sprintf("%d 项未解决（%s）", count, detail)
		}
	}
	if isEn {
		return fmt.Sprintf("%d unresolved", count)
	}
	return fmt.Sprintf("%d 项未解决", count)
}

func firstNonEmptyLine(s string) string {
	for _, ln := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if tr := strings.TrimSpace(ln); tr != "" {
			return tr
		}
	}
	return ""
}

func flattenCompactRunes(s string, maxRunes int) string {
	flat := strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 {
		return flat
	}
	runes := []rune(flat)
	if len(runes) <= maxRunes {
		return flat
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

func buildCompactCommandLocalized(brief handoff.Brief, confirmedConv bool) *LocalizedTextDTO {
	return &LocalizedTextDTO{
		Zh: buildCompactCommand(brief, confirmedConv, "zh"),
		En: buildCompactCommand(brief, confirmedConv, "en"),
	}
}

func buildCompactCommand(brief handoff.Brief, confirmedConv bool, lang string) string {
	isEn := strings.EqualFold(strings.TrimSpace(lang), "en")
	tail := "丢弃中间翻文件与旧试错日志；压缩后调用 ctx_resume({}) 继续当前任务。"
	generic := "/compact 保留当前任务目标、用户红线约束、已修改文件与未通过测试；" + tail
	sep, itemSep, prefix := "；", "；", "/compact 保留："
	if isEn {
		tail = "Drop exploratory reads and stale logs; call ctx_resume({}) after compacting and continue."
		generic = "/compact Preserve current task goal, user constraints, modified files, and failing checks; " + tail
		sep, itemSep, prefix = "; ", " | ", "/compact Preserve: "
	}
	if !confirmedConv {
		return flattenCompactRunes(generic, compactCommandMaxRunes)
	}
	suffix := sep + tail
	bodyBudget := compactCommandMaxRunes - len([]rune(prefix)) - len([]rune(suffix))
	if bodyBudget < 24 {
		return flattenCompactRunes(generic, compactCommandMaxRunes)
	}

	cp := store.RedactSessionCheckpoint(brief.Checkpoint)
	var segments []string
	if len(cp.ModifiedFiles) > 0 {
		limit := min(6, len(cp.ModifiedFiles))
		shown := make([]string, 0, limit)
		for _, f := range cp.ModifiedFiles[:limit] {
			if clean := flattenCompactRunes(f, 64); clean != "" {
				shown = append(shown, clean)
			}
		}
		if len(shown) > 0 {
			total := max(cp.ModifiedFileCount, len(cp.ModifiedFiles))
			extra := ""
			if total > len(shown) {
				extra = fmt.Sprintf(" (+%d more)", total-len(shown))
			}
			label := "已改文件："
			if isEn {
				label = "Modified: "
			}
			segments = append(segments, label+strings.Join(shown, ", ")+extra)
		}
	}

	var failing []string
	var passing []string
	collectSlot := func(kind string, slot *store.VerificationSlot) {
		if slot == nil {
			return
		}
		totalUnresolved := effectiveUnresolvedCount(slot)
		if slot.OK && totalUnresolved == 0 {
			return
		}
		if slot.OK {
			if passCmd := flattenCompactRunes(slot.Command, 48); passCmd != "" {
				passing = append(passing, passCmd)
			}
			failing = append(failing, formatCompactUnresolved(totalUnresolved, slot.UnresolvedFailures, isEn))
			return
		}
		cmd := flattenCompactRunes(slot.Command, 48)
		if cmd == "" {
			cmd = kind
		}
		errLine := flattenCompactRunes(firstNonEmptyLine(slot.FailureExcerpt), 72)
		if errLine == "" {
			errLine = flattenCompactRunes(slot.Summary, 72)
		}
		entry := cmd
		if errLine != "" {
			entry = cmd + ": " + errLine
		}
		if totalUnresolved > 1 {
			if isEn {
				entry = fmt.Sprintf("%s (%d unresolved)", entry, totalUnresolved)
			} else {
				entry = fmt.Sprintf("%s（%d 项未解决）", entry, totalUnresolved)
			}
		}
		failing = append(failing, entry)
	}
	collectSlot("test", cp.LastTest)
	collectSlot("build", cp.LastBuild)
	if len(failing) > 0 {
		label := "未通过检查："
		if isEn {
			label = "Failing: "
		}
		segments = append(segments, label+strings.Join(failing, itemSep))
	}
	if len(passing) > 0 {
		label := "最近通过："
		if isEn {
			label = "Latest pass: "
		}
		segments = append(segments, label+strings.Join(passing, itemSep))
	}

	if len(brief.OpenTasks) > 0 {
		limit := min(3, len(brief.OpenTasks))
		tasks := make([]string, 0, limit)
		for _, task := range brief.OpenTasks[:limit] {
			if clean := flattenCompactRunes(task, 72); clean != "" {
				tasks = append(tasks, clean)
			}
		}
		if len(tasks) > 0 {
			label := "当前待办："
			if isEn {
				label = "Next: "
			}
			segments = append(segments, label+strings.Join(tasks, itemSep))
		}
	}

	if len(segments) == 0 {
		return flattenCompactRunes(generic, compactCommandMaxRunes)
	}

	var kept []string
	used := 0
	sepLen := len([]rune(sep))
	for _, seg := range segments {
		joinCost := 0
		if len(kept) > 0 {
			joinCost = sepLen
		}
		rem := bodyBudget - used - joinCost
		if rem <= 0 {
			break
		}
		segLen := len([]rune(seg))
		if segLen <= rem {
			kept = append(kept, seg)
			used += joinCost + segLen
		} else if rem >= 18 {
			if clipped := flattenCompactRunes(seg, rem); clipped != "" {
				kept = append(kept, clipped)
			}
			break
		}
	}
	if len(kept) == 0 {
		return flattenCompactRunes(generic, compactCommandMaxRunes)
	}
	return flattenCompactRunes(prefix+strings.Join(kept, sep)+suffix, compactCommandMaxRunes)
}
