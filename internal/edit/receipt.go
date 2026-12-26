package edit

import (
	"agy-dart/internal/lazyre"
	"fmt"
	"strconv"
	"strings"
)

func (r Receipt) Markdown() string {
	var b strings.Builder

	switch {
	case len(r.RolledBack) > 0:
		b.WriteString("Write failed (changes rolled back):\nRolled back:\n")
		for _, p := range r.RolledBack {
			fmt.Fprintf(&b, "- %s\n", p)
		}
		if len(r.Errors) > 0 {
			b.WriteString("\nErrors:\n")
			for _, e := range r.Errors {
				fmt.Fprintf(&b, "- %s\n", e.Error())
			}
		}
		return strings.TrimRight(b.String(), "\n")

	case r.Aborted || (len(r.Applied) == 0 && len(r.Errors) > 0):
		b.WriteString("Atomic edit aborted (0 files modified):\n")
		for _, e := range r.Errors {
			fmt.Fprintf(&b, "- %s\n", e.Error())
		}
		return strings.TrimRight(b.String(), "\n")

	case len(r.Errors) > 0:
		total := len(r.Applied) + len(r.Errors)
		if r.DryRun {
			fmt.Fprintf(&b, "Partial dry-run (%d/%d file(s) valid; %d file(s) failed):\nApplied:\n", len(r.Applied), total, len(r.Errors))
		} else {
			fmt.Fprintf(&b, "Partial edit applied (%d/%d file(s) written; %d file(s) failed — do NOT re-send applied files):\nApplied:\n", len(r.Applied), total, len(r.Errors))
		}
		for _, a := range r.Applied {
			writeAppliedLine(&b, a)
		}
		b.WriteString("\nFailed (fix only these):\n")
		for _, e := range r.Errors {
			fmt.Fprintf(&b, "- %s\n", e.Error())
		}
		return strings.TrimRight(b.String(), "\n")

	default:
		if r.DryRun {
			fmt.Fprintf(&b, "Dry run validated %d file(s) (0 files modified):\n", len(r.Applied))
		} else {
			fmt.Fprintf(&b, "Applied edits to %d file(s):\n", len(r.Applied))
		}
		for _, a := range r.Applied {
			writeAppliedLine(&b, a)
		}
		return strings.TrimRight(b.String(), "\n")
	}
}

func writeAppliedLine(b *strings.Builder, a AppliedFile) {
	deltaStr := strconv.Itoa(a.LineDelta)
	if a.LineDelta >= 0 {
		deltaStr = "+" + deltaStr
	}
	if a.Created {
		fmt.Fprintf(b, "- %s: created, lines %s\n", a.Path, deltaStr)
		return
	}
	suffix := "es"
	if a.HunkCount == 1 {
		suffix = ""
	}
	shiftNote := ""
	if len(a.ShiftedHunks) > 0 {
		shiftNote = "; auto-shifted " + strings.Join(a.ShiftedHunks, ", ")
	}
	fmt.Fprintf(b, "- %s: updated (%d match%s%s), lines %s\n", a.Path, a.HunkCount, suffix, shiftNote, deltaStr)
}

var (
	appliedCreatedRE = lazyre.New(`^-\s+(.+?):\s+created,\s+lines\s+([+-]?\d+)$`)
	appliedUpdatedRE = lazyre.New(`^-\s+(.+?):\s+updated\s+\((\d+)\s+match(?:es)?(?:;\s+auto-shifted\s+([^)]+))?\),\s+lines\s+([+-]?\d+)$`)
)

func ParseReceipt(markdown string) (Receipt, bool) {
	trimmed := strings.TrimSpace(markdown)
	if trimmed == "" {
		return Receipt{}, false
	}
	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	header := strings.TrimSpace(lines[0])

	var r Receipt
	section := ""

	switch {
	case strings.HasPrefix(header, "Applied edits to "):
		section = "applied"
	case strings.HasPrefix(header, "Dry run validated "):
		r.DryRun = true
		section = "applied"
	case strings.HasPrefix(header, "Partial dry-run "):
		r.DryRun = true
	case strings.HasPrefix(header, "Partial edit applied "):
	case strings.HasPrefix(header, "Atomic edit aborted ") || strings.HasPrefix(header, "Edit aborted ") || strings.HasPrefix(header, "Validation failed "):
		r.Aborted = true
		section = "errors"
	case strings.HasPrefix(header, "Write failed (changes rolled back)"):
	default:
		return Receipt{}, false
	}

	for _, rawLine := range lines[1:] {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		switch line {
		case "Applied:":
			section = "applied"
			continue
		case "Failed (fix only these):", "Errors:":
			section = "errors"
			continue
		case "Rolled back:":
			section = "rolledback"
			continue
		}
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		switch section {
		case "applied":
			if m := appliedCreatedRE.FindStringSubmatch(line); m != nil {
				delta, _ := strconv.Atoi(m[2])
				r.Applied = append(r.Applied, AppliedFile{
					Path:      m[1],
					Created:   true,
					HunkCount: 1,
					LineDelta: delta,
				})
			} else if m := appliedUpdatedRE.FindStringSubmatch(line); m != nil {
				cnt, _ := strconv.Atoi(m[2])
				var shifted []string
				if strings.TrimSpace(m[3]) != "" {
					for _, s := range strings.Split(m[3], ",") {
						if tr := strings.TrimSpace(s); tr != "" {
							shifted = append(shifted, tr)
						}
					}
				}
				delta, _ := strconv.Atoi(m[4])
				r.Applied = append(r.Applied, AppliedFile{
					Path:         m[1],
					Created:      false,
					HunkCount:    cnt,
					LineDelta:    delta,
					ShiftedHunks: shifted,
				})
			}
		case "rolledback":
			r.RolledBack = append(r.RolledBack, strings.TrimSpace(strings.TrimPrefix(line, "- ")))
		case "errors":
			body := strings.TrimPrefix(line, "- ")
			if idx := strings.Index(body, ": "); idx > 0 {
				r.Errors = append(r.Errors, FileError{
					Path:    body[:idx],
					Message: body[idx+2:],
				})
			} else {
				r.Errors = append(r.Errors, FileError{Message: body})
			}
		}
	}
	return r, true
}
