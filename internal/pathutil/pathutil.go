package pathutil

import (
	"agy-dart/internal/lazyre"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Abs string

type ConfirmedRoot struct {
	logical Abs
	real    Abs
}

type SafePath struct {
	root ConfirmedRoot
	rel  string
	abs  Abs
	real Abs
}

var installedPluginPathRE = lazyre.New(
	`(?i)/(?:\.gemini/(?:config|antigravity)/plugins|\.agents/plugins|\.t3/userdata/providers/antigravity/[^/]+/(?:\.gemini/config/)?plugins)/agy-dart(?:/|$)`,
)

func stripExtendedPrefix(p string) string {
	if isWindowsVolumeGUIDPath(p) {
		if strings.HasPrefix(p, `\??\`) {
			return `\\?\` + p[4:]
		}
		return p
	}
	if len(p) >= 8 && strings.EqualFold(p[:8], `\\?\UNC\`) {
		return `\\` + p[8:]
	}
	if len(p) >= 8 && strings.EqualFold(p[:8], `//?/UNC/`) {
		return `//` + p[8:]
	}
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `//?/`) {
		return p[4:]
	}
	return p
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func Resolve(base, p string) (Abs, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("pathutil: empty path")
	}
	p = stripExtendedPrefix(p)
	var target string
	if filepath.IsAbs(p) {
		target = p
	} else if base != "" {
		target = filepath.Join(stripExtendedPrefix(base), p)
	} else {
		target = p
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	return Abs(filepath.Clean(stripExtendedPrefix(abs))), nil
}

func isWindowsVolumeGUIDPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.HasPrefix(lower, `\\?\volume{`) ||
		strings.HasPrefix(lower, `//?/volume{`) ||
		strings.HasPrefix(lower, `\??\volume{`)
}

func Real(p Abs) (Abs, error) {
	if p == "" {
		return "", errors.New("pathutil: empty path")
	}
	return realPath(p)
}

func ConfirmRoot(raw string) (ConfirmedRoot, error) {
	logical, err := Resolve("", raw)
	if err != nil {
		return ConfirmedRoot{}, err
	}
	info, err := os.Stat(string(logical))
	if err != nil {
		return ConfirmedRoot{}, err
	}
	if !info.IsDir() {
		return ConfirmedRoot{}, fmt.Errorf("pathutil: root is not a directory: %s", logical)
	}
	realPath, err := Real(logical)
	if err != nil {
		return ConfirmedRoot{}, err
	}
	return ConfirmedRoot{logical: logical, real: realPath}, nil
}

func (r ConfirmedRoot) Logical() Abs { return r.logical }
func (r ConfirmedRoot) Real() Abs    { return r.real }

func (s SafePath) Root() ConfirmedRoot { return s.root }
func (s SafePath) Rel() string         { return s.rel }
func (s SafePath) Abs() Abs            { return s.abs }
func (s SafePath) Real() Abs           { return s.real }

func resolveRealAllowMissing(target Abs) (Abs, error) {
	cur := string(target)
	var tail []string
	for {
		realCur, err := Real(Abs(cur))
		if err == nil {
			if len(tail) == 0 {
				return realCur, nil
			}
			parts := make([]string, 0, 1+len(tail))
			parts = append(parts, string(realCur))
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return Abs(filepath.Clean(filepath.Join(parts...))), nil
		}
		if _, lerr := os.Lstat(cur); lerr == nil {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func (r ConfirmedRoot) ResolveSafe(relOrAbs string) (SafePath, error) {
	if r.logical == "" || r.real == "" {
		return SafePath{}, errors.New("pathutil: unconfirmed root")
	}
	logicalTarget, err := Resolve(string(r.logical), relOrAbs)
	if err != nil {
		return SafePath{}, err
	}
	if !Contains(r.logical, logicalTarget) {
		return SafePath{}, fmt.Errorf("pathutil: path %q escapes root %q", logicalTarget, r.logical)
	}
	realTarget, err := resolveRealAllowMissing(logicalTarget)
	if err != nil {
		return SafePath{}, err
	}
	if !Contains(r.real, realTarget) {
		return SafePath{}, fmt.Errorf("pathutil: realpath %q escapes root %q", realTarget, r.real)
	}
	rel, err := filepath.Rel(string(r.logical), string(logicalTarget))
	if err != nil {
		return SafePath{}, err
	}
	relSlash := filepath.ToSlash(rel)
	if relSlash == ".." || strings.HasPrefix(relSlash, "../") {
		return SafePath{}, fmt.Errorf("pathutil: relative path %q escapes root", relSlash)
	}
	return SafePath{
		root: r,
		rel:  relSlash,
		abs:  logicalTarget,
		real: realTarget,
	}, nil
}

func StripNTFS(p string) string {
	if p == "" {
		return ""
	}
	s := strings.ReplaceAll(p, `\`, `/`)
	if len(s) >= 8 && (strings.EqualFold(s[:8], `//?/unc/`) || strings.EqualFold(s[:8], `//./unc/`)) {
		s = `//` + s[8:]
	} else if strings.HasPrefix(s, `//?/`) || strings.HasPrefix(s, `//./`) {
		s = s[4:]
	}

	drivePrefix := ""
	if len(s) >= 2 && isASCIIAlpha(s[0]) && s[1] == ':' {
		drivePrefix = s[:2]
		s = s[2:]
	}

	segs := strings.Split(s, "/")
	for i, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		if colon := strings.IndexByte(seg, ':'); colon > 0 {
			seg = seg[:colon]
		}
		seg = strings.TrimRight(seg, ". ")
		segs[i] = seg
	}
	return drivePrefix + strings.Join(segs, "/")
}

// ParseLocalFileURI parses a local file:// URI into a native filesystem path,
// rejecting userinfo, non-localhost hosts, ports, queries, and fragments.
func ParseLocalFileURI(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(s), "file://") {
		return "", false
	}
	if strings.ContainsRune(s, '#') {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Opaque != "" {
		return "", false
	}
	if u.User != nil || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) {
		return "", false
	}
	if u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && isASCIIAlpha(p[1]) && p[2] == ':' {
		p = p[1:]
	}
	if p == "" {
		return "", false
	}
	return filepath.FromSlash(p), true
}

func ExpandHome(p, home string) string {
	if home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(home, p[2:])
	}
	return p
}

func Key(p Abs) string {
	s := filepath.ToSlash(string(p))
	if len(s) >= 2 && isASCIIAlpha(s[0]) && s[1] == ':' {
		if s[0] >= 'A' && s[0] <= 'Z' {
			s = string(s[0]+('a'-'A')) + s[1:]
		}
	}
	if s != "/" && !(len(s) == 3 && s[1] == ':' && s[2] == '/') {
		s = strings.TrimRight(s, "/")
	}
	return s
}

func Contains(dir, p Abs) bool {
	if dir == "" || p == "" {
		return false
	}
	d := Key(dir)
	t := Key(p)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		d = strings.ToLower(d)
		t = strings.ToLower(t)
	}
	if t == d {
		return true
	}
	prefix := d
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return strings.HasPrefix(t, prefix)
}

func InsideInstalledPlugin(p Abs, extraRoots ...Abs) bool {
	if p == "" {
		return false
	}
	k := Key(p)
	if installedPluginPathRE.MatchString(k) {
		return true
	}
	for _, r := range extraRoots {
		if r != "" && Contains(r, p) {
			return true
		}
	}
	return false
}

func UnshimScoop(binPath string) string {
	if !strings.HasSuffix(strings.ToLower(binPath), ".exe") {
		return binPath
	}
	shimPath := binPath[:len(binPath)-4] + ".shim"
	st, err := os.Stat(shimPath)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > 4096 {
		return binPath
	}
	raw, err := os.ReadFile(shimPath)
	if err != nil {
		return binPath
	}
	var target, extraArgs string
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		val := strings.TrimSpace(line[eq+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = strings.TrimSpace(val[1 : len(val)-1])
		}
		switch key {
		case "path":
			target = val
		case "args":
			extraArgs = val
		}
	}
	if target == "" || extraArgs != "" {
		return binPath
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(shimPath), target)
	}
	target = filepath.Clean(target)
	tst, err := os.Stat(target)
	if err != nil || !tst.Mode().IsRegular() {
		return binPath
	}
	return target
}
