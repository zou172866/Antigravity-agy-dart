package devtools

import (
	"agy-dart/internal/config"
	"agy-dart/internal/security"
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"
)

// RenderRetroHTML renders a zero-external-URL single-file offline HTML retrospective report card.
// Strictly complies with font policy: `'Source Han Sans CN', sans-serif` only.
func RenderRetroHTML(report RetroAuditReport) string {
	ov := report.Overview
	fr := report.FrictionSignals
	drags := fr.SafetyAndCacheDrags
	sm := drags.SafetyMonitor
	hitPct := strconv.FormatFloat(roundFloat(ov.AvgCacheHitRate*100, 1), 'f', -1, 64) + "%"

	esc := html.EscapeString

	var workHTML strings.Builder
	if len(report.WorkingWell) == 0 {
		workHTML.WriteString(`<p class="muted">暂无显著标杆会话样本。</p>`)
	} else {
		workHTML.WriteString("<ul>")
		for _, w := range report.WorkingWell {
			fmt.Fprintf(&workHTML, "<li><strong>%s</strong>：%s</li>", esc(w.Pattern), esc(w.Detail))
		}
		workHTML.WriteString("</ul>")
	}

	var hotHTML strings.Builder
	if len(fr.HotFiles) == 0 {
		hotHTML.WriteString(`<p class="muted">未检测到跨会话重复编辑失败热点。</p>`)
	} else {
		hotHTML.WriteString(`<table><thead><tr><th>文件路径</th><th>失败轮次</th><th>编辑次数</th><th>涉及会话</th></tr></thead><tbody>`)
		for _, f := range fr.HotFiles {
			fmt.Fprintf(&hotHTML, "<tr><td><code>%s</code></td><td>%d</td><td>%d</td><td>%d</td></tr>", esc(f.Path), f.FailCycles, f.Edits, f.Sessions)
		}
		hotHTML.WriteString(`</tbody></table>`)
	}

	var corrHTML strings.Builder
	if len(fr.UserCorrections) == 0 {
		corrHTML.WriteString(`<p class="muted">窗口内未检测到显著纠偏/打断短句。</p>`)
	} else {
		corrHTML.WriteString("<ul>")
		for _, c := range fr.UserCorrections {
			fmt.Fprintf(&corrHTML, "<li>%s</li>", esc(c))
		}
		corrHTML.WriteString("</ul>")
	}

	var errHTML strings.Builder
	if len(fr.RecurringErrors) == 0 {
		errHTML.WriteString(`<p class="muted">未检测到重复失败签名。</p>`)
	} else {
		errHTML.WriteString("<ul>")
		for _, e := range fr.RecurringErrors {
			fmt.Fprintf(&errHTML, "<li><code>%s</code> — %d 次（%d 会话）</li>", esc(e.Signature), e.Count, e.Sessions)
		}
		errHTML.WriteString("</ul>")
	}

	safetySummary := "本机未检测到 safety-audit-state.json"
	if sm.Available {
		safetySummary = fmt.Sprintf("预检 %d 次 · 重审 %d 次 · 429 %d 次", sm.PrecheckCalls, sm.HeavyCalls, sm.RateLimit429Count)
	}

	var ruleHTML strings.Builder
	if len(report.RuleCandidatesHint) == 0 {
		ruleHTML.WriteString(`<p class="muted">暂无自动提取的规则补丁种子。</p>`)
	} else {
		ruleHTML.WriteString("<ul>")
		for _, r := range report.RuleCandidatesHint {
			fmt.Fprintf(&ruleHTML, "<li><code>%s</code> %s → %s</li>", esc(r.Source), esc(r.Signal), esc(r.Focus))
		}
		ruleHTML.WriteString("</ul>")
	}

	var ablHTML strings.Builder
	if len(report.AblationCandidates) == 0 {
		ablHTML.WriteString(`<p class="muted">暂未检测到需消融精简的工作区规则或技能。</p>`)
	} else {
		ablHTML.WriteString("<ul>")
		for _, a := range report.AblationCandidates {
			fmt.Fprintf(&ablHTML, "<li><code>%s</code> — %s → %s</li>", esc(a.Target), esc(a.Signal), esc(a.Action))
		}
		ablHTML.WriteString("</ul>")
	}

	var skillHTML strings.Builder
	if len(report.SkillCandidates) == 0 {
		skillHTML.WriteString(`<p class="muted">窗口内暂无满足多步零纠偏条件的成功轨迹。</p>`)
	} else {
		skillHTML.WriteString("<ul>")
		for _, sk := range report.SkillCandidates {
			goalSuffix := ""
			if sk.SampleGoal != "" {
				goalSuffix = " · " + esc(sk.SampleGoal)
			}
			fmt.Fprintf(&skillHTML, "<li><code>%s</code>（%d 场，均 %s 次工具）%s</li>",
				esc(sk.Workflow), sk.Sessions, strconv.FormatFloat(sk.AvgTools, 'f', -1, 64), goalSuffix)
		}
		skillHTML.WriteString("</ul>")
	}

	fromStr := ov.TimeRange.From
	if fromStr == "" {
		fromStr = "-"
	}
	toStr := ov.TimeRange.To
	if toStr == "" {
		toStr = "-"
	}

	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:;">
<title>agy-dart 跨会话复盘报告 (%s .. %s)</title>
<style>
  :root {
    --bg: #0f172a;
    --card: #1e293b;
    --border: #334155;
    --text: #f1f5f9;
    --muted: #94a3b8;
    --accent: #38bdf8;
    --ok: #34d399;
    --warn: #fbbf24;
    --bad: #f87171;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    padding: 24px;
    background: var(--bg);
    color: var(--text);
    font-family: 'Source Han Sans CN', sans-serif;
    font-variant-numeric: lining-nums tabular-nums;
    font-synthesis-weight: none;
    line-height: 1.55;
  }
  .wrap { max-width: 960px; margin: 0 auto; }
  h1 { margin: 0 0 6px; font-size: 22px; font-weight: 700; }
  h2 { margin: 0 0 10px; font-size: 16px; font-weight: 700; color: var(--accent); }
  .sub { color: var(--muted); font-size: 13px; margin-bottom: 18px; }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; margin-bottom: 18px; }
  .kpi { background: var(--card); border: 1px solid var(--border); border-radius: 10px; padding: 14px; }
  .kpi-label { font-size: 12px; color: var(--muted); }
  .kpi-val { font-size: 22px; font-weight: 700; margin-top: 4px; }
  .card { background: var(--card); border: 1px solid var(--border); border-radius: 10px; padding: 16px; margin-bottom: 14px; }
  table { width: 100%%; border-collapse: collapse; font-size: 13px; }
  th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid var(--border); }
  th { color: var(--muted); font-weight: 500; }
  ul { margin: 0; padding-left: 18px; font-size: 13px; }
  li { margin-bottom: 6px; }
  code { background: #0b1220; padding: 2px 6px; border-radius: 4px; font-family: 'Source Han Sans CN', sans-serif; font-size: 12px; }
  .muted { color: var(--muted); font-size: 13px; margin: 0; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .bad { color: var(--bad); }
</style>
</head>
<body>
<div class="wrap">
  <h1>agy-dart 跨会话摩擦复盘报告</h1>
  <div class="sub">区间：%s ~ %s · 近 %d 天 · 本地只读零外链生成</div>

  <div class="grid">
    <div class="kpi"><div class="kpi-label">匹配会话 / 已扫描</div><div class="kpi-val">%d / %d</div></div>
    <div class="kpi"><div class="kpi-label">平均缓存命中率</div><div class="kpi-val ok">%s</div></div>
    <div class="kpi"><div class="kpi-label">高上下文 (&gt;130k)</div><div class="kpi-val warn">%d (%s%%)</div></div>
    <div class="kpi"><div class="kpi-label">低命中会话 (&lt;50%%)</div><div class="kpi-val bad">%d</div></div>
  </div>

  <div class="card">
    <h2>1. 标杆高效模式 (Working Well)</h2>
    %s
  </div>

  <div class="card">
    <h2>2. 热点震荡文件 (Hot Files)</h2>
    %s
  </div>

  <div class="card">
    <h2>3. 用户纠偏信号 (仅 USER_INPUT 脱敏短句)</h2>
    %s
  </div>

  <div class="card">
    <h2>4. 高频报错签名与缓存/安检拖累</h2>
    %s
    <p class="muted" style="margin-top:10px;">Safety Monitor：%s</p>
  </div>

  <div class="card">
    <h2>5. 规则补丁候选种子 (AGENTS.md / /learn)</h2>
    %s
  </div>

  <div class="card">
    <h2>6. 可消融精简候选与可沉淀 Skill 轨迹</h2>
    %s
    <h3 style="margin:12px 0 6px;font-size:14px;color:var(--muted);">零纠偏成功轨迹（可反推精简 Skill）</h3>
    %s
  </div>
</div>
</body>
</html>
`,
		esc(ov.TimeRange.From), esc(ov.TimeRange.To),
		esc(fromStr), esc(toStr), ov.WindowDays,
		ov.SessionsMatched, ov.SessionsScanned,
		esc(hitPct),
		ov.HighContextSessions, strconv.FormatFloat(ov.HighContextPct, 'f', -1, 64),
		drags.LowCacheHitSessions,
		workHTML.String(),
		hotHTML.String(),
		corrHTML.String(),
		errHTML.String(), esc(safetySummary),
		ruleHTML.String(),
		ablHTML.String(),
		skillHTML.String(),
	)
}

func isSensitiveHTMLTarget(p string) bool {
	if p == "" {
		return false
	}
	if ok, _ := security.DetectSensitiveFile(p); ok {
		return true
	}
	return retroSensitiveHTMLRE.MatchString(filepath.ToSlash(p))
}

func collectSystemAncestorKeys(homeDir string) map[string]struct{} {
	keys := make(map[string]struct{})
	addAncestors := func(p string) {
		if p == "" {
			return
		}
		cur, err := filepath.Abs(p)
		if err != nil {
			return
		}
		for i := 0; i < 32 && cur != ""; i++ {
			k := cur
			if runtime.GOOS == "windows" {
				k = strings.ToLower(k)
			}
			keys[k] = struct{}{}
			next := filepath.Dir(cur)
			if next == "" || next == cur {
				break
			}
			cur = next
		}
	}
	addAncestors(os.TempDir())
	addAncestors(homeDir)
	return keys
}

type SafeHTMLOutputPath struct {
	AbsTarget       string
	CanonicalTarget string
	ParentDir       string
}

// ResolveSafeHTMLOutputPath validates and canonicalizes an HTML output path, refusing UNC, sensitive, and symlink paths.
func ResolveSafeHTMLOutputPath(rawHTMLPath string, homeDir string) (SafeHTMLOutputPath, error) {
	trimmed := strings.TrimSpace(rawHTMLPath)
	if trimmed == "" {
		return SafeHTMLOutputPath{}, errors.New("HTML output path must be a non-empty string")
	}
	if strings.ContainsRune(trimmed, 0) {
		return SafeHTMLOutputPath{}, errors.New("refusing HTML output path containing NUL byte")
	}
	if isUNCPath(trimmed) {
		return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report to UNC path: %s", trimmed)
	}
	absTarget, err := filepath.Abs(trimmed)
	if err != nil {
		return SafeHTMLOutputPath{}, err
	}
	if isUNCPath(absTarget) {
		return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report to UNC path: %s", absTarget)
	}
	if isSensitiveHTMLTarget(absTarget) {
		return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report to sensitive path: %s", absTarget)
	}
	if lst, lErr := os.Lstat(absTarget); lErr == nil {
		if lst.Mode()&os.ModeSymlink != 0 || !lst.Mode().IsRegular() {
			return SafeHTMLOutputPath{}, fmt.Errorf("refusing to overwrite symlink or non-regular file: %s", absTarget)
		}
	} else if !errors.Is(lErr, os.ErrNotExist) {
		return SafeHTMLOutputPath{}, lErr
	}

	systemAncestors := collectSystemAncestorKeys(homeDir)
	parentDir := filepath.Dir(absTarget)
	var missingTail []string
	cur := parentDir
	existingAncestor := ""
	for depth := 0; depth < 64; depth++ {
		lst, lErr := os.Lstat(cur)
		if lErr == nil {
			curKey := cur
			if runtime.GOOS == "windows" {
				curKey = strings.ToLower(curKey)
			}
			if lst.Mode()&os.ModeSymlink != 0 {
				if _, ok := systemAncestors[curKey]; !ok {
					return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report through symlinked parent directory: %s", cur)
				}
			}
			st := lst
			if lst.Mode()&os.ModeSymlink != 0 {
				var sErr error
				st, sErr = os.Stat(cur)
				if sErr != nil {
					return SafeHTMLOutputPath{}, sErr
				}
			}
			if !st.IsDir() {
				return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report: parent path is not a directory: %s", cur)
			}
			existingAncestor = cur
			break
		}
		if !errors.Is(lErr, os.ErrNotExist) {
			return SafeHTMLOutputPath{}, lErr
		}
		next := filepath.Dir(cur)
		if next == "" || next == cur {
			return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report: no existing parent directory for %s", absTarget)
		}
		missingTail = append([]string{filepath.Base(cur)}, missingTail...)
		cur = next
	}
	if existingAncestor == "" {
		return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report: parent directory resolution exceeded depth limit for %s", absTarget)
	}

	walk := existingAncestor
	for depth := 0; depth < 64; depth++ {
		walkKey := walk
		if runtime.GOOS == "windows" {
			walkKey = strings.ToLower(walkKey)
		}
		if _, ok := systemAncestors[walkKey]; !ok {
			if lst, lErr := os.Lstat(walk); lErr == nil && lst.Mode()&os.ModeSymlink != 0 {
				return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report through symlinked parent directory: %s", walk)
			}
		}
		next := filepath.Dir(walk)
		if next == "" || next == walk {
			break
		}
		walk = next
	}

	realAncestor, err := resolveCanonicalLocal(existingAncestor)
	if err != nil {
		return SafeHTMLOutputPath{}, err
	}
	if isUNCPath(realAncestor) {
		return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report to UNC realpath: %s", realAncestor)
	}
	canonicalParent := realAncestor
	if len(missingTail) > 0 {
		canonicalParent = filepath.Join(append([]string{realAncestor}, missingTail...)...)
	}
	canonicalTarget := filepath.Join(canonicalParent, filepath.Base(absTarget))
	if isUNCPath(canonicalTarget) {
		return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report to UNC realpath: %s", canonicalTarget)
	}
	if isSensitiveHTMLTarget(canonicalTarget) {
		return SafeHTMLOutputPath{}, fmt.Errorf("refusing to write HTML report to sensitive canonical path: %s", canonicalTarget)
	}
	return SafeHTMLOutputPath{
		AbsTarget:       absTarget,
		CanonicalTarget: canonicalTarget,
		ParentDir:       canonicalParent,
	}, nil
}

func writeSafeRetroHTML(rawHTMLPath, homeDir string, report RetroAuditReport) error {
	safeHTML, err := ResolveSafeHTMLOutputPath(rawHTMLPath, homeDir)
	if err != nil {
		return err
	}
	content := RenderRetroHTML(report)
	if err := os.MkdirAll(safeHTML.ParentDir, 0o755); err != nil {
		return err
	}
	finalRealParent, err := resolveCanonicalLocal(safeHTML.ParentDir)
	if err != nil {
		return err
	}
	norm := func(p string) string {
		if runtime.GOOS == "windows" {
			return strings.ToLower(p)
		}
		return p
	}
	if isUNCPath(finalRealParent) || norm(finalRealParent) != norm(safeHTML.ParentDir) {
		return fmt.Errorf("refusing to write HTML report: parent directory changed to symlink/unexpected realpath: %s", finalRealParent)
	}
	finalTarget := filepath.Join(finalRealParent, filepath.Base(safeHTML.CanonicalTarget))
	if isSensitiveHTMLTarget(finalTarget) {
		return fmt.Errorf("refusing to write HTML report to sensitive path: %s", finalTarget)
	}
	if lst, lErr := os.Lstat(finalTarget); lErr == nil {
		if lst.Mode()&os.ModeSymlink != 0 || !lst.Mode().IsRegular() {
			return fmt.Errorf("refusing to overwrite symlink or non-regular file: %s", finalTarget)
		}
	} else if !errors.Is(lErr, os.ErrNotExist) {
		return lErr
	}
	return os.WriteFile(finalTarget, []byte(content), 0o644)
}

// RunRetroAudit runs AuditRetro, optionally writes the offline HTML report, and formats JSON or Markdown.
func RunRetroAudit(_ context.Context, env config.Env, opts RetroAuditOptions) (string, error) {
	if opts.Env == nil {
		opts.Env = env
	}
	if opts.Env == nil {
		opts.Env = config.OSEnv()
	}

	asJSON := opts.JSON || strings.EqualFold(strings.TrimSpace(opts.Format), "json")
	rep := AuditRetro(opts)

	if strings.TrimSpace(opts.HTMLPath) != "" {
		if err := writeSafeRetroHTML(opts.HTMLPath, opts.Env.Home(), rep); err != nil {
			return "", err
		}
	}

	if asJSON {
		pretty, err := formatJSON(rep)
		if err != nil {
			return "", err
		}
		if len(pretty) <= MaxRetroSummaryBytes {
			return pretty, nil
		}
		compact, err := marshalCompactNoEscape(rep)
		if err != nil {
			return "", err
		}
		return string(compact) + "\n", nil
	}

	md := FormatRetroMarkdown(rep)
	if strings.TrimSpace(opts.HTMLPath) != "" {
		note := fmt.Sprintf("\n\nOffline HTML report written to: %s", opts.HTMLPath)
		if utf8.ValidString(md + note) {
			md += note
		}
	}
	return md, nil
}

// RetroAuditHelp returns CLI usage text for `agy-dart audit retro`.
func RetroAuditHelp() string {
	return `Usage: agy-dart audit retro [options]

Options:
  --days <N>            Lookback window in days (default: 14)
  --recent <N>          Max recent sessions to aggregate (default: 40)
  --workspace, -w <dir> Filter sessions by workspace & read topics/pitfalls.md
  --format <md|json>    Output format (default: md)
  --json                Shorthand for --format json
  --html <path>         Write single-file offline HTML report card
  --brain-root <dir>    Override brain root directory (repeatable, for testing)
  --memory-dir <dir>    Override memory bank directory
  --safety-state <path> Override safety-audit-state.json path
  -h, --help            Show this help`
}
