package outline

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"agy-dart/internal/ignore"
)

type TreeNode struct {
	Name     string
	RelPosix string
	IsDir    bool
	Children []TreeNode
}

type Tree struct {
	Root  string
	Nodes []TreeNode
	Files int
	Dirs  int
}

type HubEntry struct {
	RelPosix string
	InDegree int
}

const (
	defaultMaxSourceFiles = 120
	defaultMaxBFSDepth    = 8
)

var priorityRootRank = map[string]int{
	"src":      0,
	"lib":      1,
	"packages": 2,
	"app":      3,
	"cmd":      4,
	"internal": 5,
	"core":     6,
	"context":  7,
	"hooks":    8,
	"fast":     9,
}

var lowPriorityDirs = map[string]bool{
	"docs": true, "doc": true, "examples": true, "example": true,
	"samples": true, "sample": true, "fixtures": true, "benchmarks": true,
	"benchmark": true, "testdata": true, "demo": true, "demos": true,
	"tests": true, "test": true, "__tests__": true, "e2e": true, "scripts": true,
}

var sourceExts = map[string]bool{
	".js": true, ".mjs": true, ".cjs": true, ".jsx": true,
	".ts": true, ".mts": true, ".cts": true, ".tsx": true,
	".vue": true, ".svelte": true,
	".py": true, ".go": true, ".rs": true, ".dart": true, ".java": true,
}

func RepoMap(root string, m *ignore.Matcher, depth int) (Tree, error) {
	if depth <= 0 {
		depth = 3
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return Tree{}, err
	}
	if m == nil {
		m = ignore.Load(absRoot, ignore.ProfileWalk)
	}
	t := Tree{Root: absRoot}
	t.Nodes = walkTree(absRoot, "", 1, depth, m, &t.Files, &t.Dirs)
	return t, nil
}

func walkTree(dir, relPrefix string, curDepth, maxDepth int, m *ignore.Matcher, files, dirs *int) []TreeNode {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		di, dj := entries[i].IsDir(), entries[j].IsDir()
		if di != dj {
			return di
		}
		return entries[i].Name() < entries[j].Name()
	})
	var nodes []TreeNode
	for _, e := range entries {
		name := e.Name()
		rel := name
		if relPrefix != "" {
			rel = relPrefix + "/" + name
		}
		isDir := e.IsDir()
		if m.Ignored(rel, isDir) {
			continue
		}
		if !isDir && strings.HasPrefix(name, ".") {
			continue
		}
		node := TreeNode{
			Name:     name,
			RelPosix: rel,
			IsDir:    isDir,
		}
		if isDir {
			*dirs++
			if curDepth < maxDepth {
				node.Children = walkTree(filepath.Join(dir, name), rel, curDepth+1, maxDepth, m, files, dirs)
			}
		} else {
			*files++
		}
		nodes = append(nodes, node)
	}
	return nodes
}

type bfsDir struct {
	abs      string
	relPosix string
	name     string
	depth    int
}

func collectSourceFiles(root string, m *ignore.Matcher, maxFiles, maxDepth int) []string {
	if maxFiles <= 0 || maxDepth < 0 {
		return nil
	}
	var files []string
	var qPrio, qNorm, qLow []bfsDir
	maxDirs := maxFiles * 4
	if maxDirs < 400 {
		maxDirs = 400
	}
	dirsVisited := 0

	sortDirs := func(s []bfsDir) {
		sort.Slice(s, func(i, j int) bool {
			ri, okI := priorityRootRank[strings.ToLower(s[i].name)]
			rj, okJ := priorityRootRank[strings.ToLower(s[j].name)]
			if okI && okJ && ri != rj {
				return ri < rj
			}
			if okI != okJ {
				return okI
			}
			return s[i].name < s[j].name
		})
	}

	enqueue := func(absDir, relPrefix string, depth int, isLowQueue bool, sameTier, lowTier *[]bfsDir) {
		entries, err := os.ReadDir(absDir)
		if err != nil {
			return
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, e := range entries {
			if len(files) >= maxFiles {
				return
			}
			name := e.Name()
			rel := name
			if relPrefix != "" {
				rel = relPrefix + "/" + name
			}
			if e.IsDir() {
				if depth > maxDepth || strings.HasPrefix(name, ".") || m.Ignored(rel, true) {
					continue
				}
				item := bfsDir{abs: filepath.Join(absDir, name), relPosix: rel, name: name, depth: depth}
				lower := strings.ToLower(name)
				if depth == 1 {
					if _, ok := priorityRootRank[lower]; ok {
						qPrio = append(qPrio, item)
					} else if lowPriorityDirs[lower] {
						qLow = append(qLow, item)
					} else {
						qNorm = append(qNorm, item)
					}
				} else if !isLowQueue && lowPriorityDirs[lower] {
					*lowTier = append(*lowTier, item)
				} else {
					*sameTier = append(*sameTier, item)
				}
				continue
			}
			if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || m.Ignored(rel, false) {
				continue
			}
			if sourceExts[strings.ToLower(path.Ext(name))] {
				files = append(files, rel)
			}
		}
	}

	dirsVisited++
	enqueue(root, "", 1, false, nil, nil)
	sortDirs(qPrio)
	sort.Slice(qNorm, func(i, j int) bool { return qNorm[i].name < qNorm[j].name })
	sort.Slice(qLow, func(i, j int) bool { return qLow[i].name < qLow[j].name })

	drain := func(q *[]bfsDir, isLow bool) {
		for head := 0; head < len(*q) && len(files) < maxFiles && dirsVisited < maxDirs; head++ {
			cur := (*q)[head]
			dirsVisited++
			var nextSame, nextLow []bfsDir
			enqueue(cur.abs, cur.relPosix, cur.depth+1, isLow, &nextSame, &nextLow)
			if len(nextSame) > 0 {
				sortDirs(nextSame)
				*q = append(*q, nextSame...)
			}
			if len(nextLow) > 0 {
				sort.Slice(nextLow, func(i, j int) bool { return nextLow[i].name < nextLow[j].name })
				qLow = append(qLow, nextLow...)
			}
		}
	}

	drain(&qPrio, false)
	drain(&qNorm, false)
	drain(&qLow, true)
	return files
}

func BuildCoreHubs(root string, m *ignore.Matcher) ([]HubEntry, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if m == nil {
		m = ignore.Load(absRoot, ignore.ProfileWalk)
	}
	rels := collectSourceFiles(absRoot, m, defaultMaxSourceFiles, defaultMaxBFSDepth)
	if len(rels) == 0 {
		return nil, nil
	}

	fileSet := make(map[string]bool, len(rels))
	goByDir := make(map[string][]string)
	for _, rel := range rels {
		fileSet[rel] = true
		if path.Ext(rel) == ".go" {
			dir := path.Dir(rel)
			if dir == "." {
				dir = ""
			}
			goByDir[dir] = append(goByDir[dir], rel)
		}
	}
	for d := range goByDir {
		sort.Strings(goByDir[d])
	}

	goModPath := readGoModName(absRoot)
	dartPkgName := readDartPkgName(absRoot)
	inDegree := make(map[string]int, len(rels))

	for _, rel := range rels {
		data, err := os.ReadFile(filepath.Join(absRoot, filepath.FromSlash(rel)))
		if err != nil || len(data) == 0 || ignore.LikelyBinary(data) {
			continue
		}
		specs := extractImportSpecs(rel, string(data))
		seenTargets := make(map[string]bool, len(specs))
		for _, spec := range specs {
			target := resolveImport(rel, spec, goModPath, dartPkgName, fileSet, goByDir)
			if target == "" || target == rel || seenTargets[target] {
				continue
			}
			seenTargets[target] = true
			inDegree[target]++
		}
	}

	hubs := make([]HubEntry, 0, len(inDegree))
	for rel, deg := range inDegree {
		if deg > 0 {
			hubs = append(hubs, HubEntry{RelPosix: rel, InDegree: deg})
		}
	}
	sort.Slice(hubs, func(i, j int) bool {
		if hubs[i].InDegree != hubs[j].InDegree {
			return hubs[i].InDegree > hubs[j].InDegree
		}
		return hubs[i].RelPosix < hubs[j].RelPosix
	})
	return hubs, nil
}

func readGoModName(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	return ""
}

func readDartPkgName(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "pubspec.yaml"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "name:") {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "name:")), `"'`)
		}
	}
	return ""
}

var (
	jsImportRE   = regexp.MustCompile(`(?:import|export)\s+(?:[^'"]*?\s+from\s+)?['"]([^'"]+)['"]`)
	jsRequireRE  = regexp.MustCompile(`\brequire\s*\(\s*['"]([^'"]+)['"]\s*\)`)
	goImportRE   = regexp.MustCompile(`"([^"\s]+)"`)
	pyFromRE     = regexp.MustCompile(`(?m)^[ \t]*from\s+(\.+[A-Za-z0-9_.]*|[A-Za-z0-9_.]+)\s+import\b`)
	pyImportRE   = regexp.MustCompile(`(?m)^[ \t]*import\s+([A-Za-z0-9_.]+)`)
	rsModRE2     = regexp.MustCompile(`(?m)^[ \t]*(?:pub\s+)?mod\s+([A-Za-z0-9_]+)\s*;`)
	rsUseRE      = regexp.MustCompile(`(?m)^[ \t]*(?:pub\s+)?use\s+crate::([A-Za-z0-9_:]+)`)
	dartImportRE = regexp.MustCompile(`(?m)^[ \t]*(?:import|export)\s+['"]([^'"]+)['"]`)
	javaImportRE = regexp.MustCompile(`(?m)^[ \t]*import\s+(?:static\s+)?([A-Za-z0-9_.]+)\s*;`)
)

func extractImportSpecs(rel, content string) []string {
	ext := strings.ToLower(path.Ext(rel))
	var out []string
	switch ext {
	case ".go":
		inBlock := false
		for _, line := range strings.Split(content, "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "import (") {
				inBlock = true
				continue
			}
			if inBlock {
				if t == ")" {
					inBlock = false
					continue
				}
				if m := goImportRE.FindStringSubmatch(t); m != nil {
					out = append(out, m[1])
				}
				continue
			}
			if strings.HasPrefix(t, "import ") {
				if m := goImportRE.FindStringSubmatch(t); m != nil {
					out = append(out, m[1])
				}
			}
		}
	case ".js", ".mjs", ".cjs", ".jsx", ".ts", ".mts", ".cts", ".tsx", ".vue", ".svelte":
		for _, m := range jsImportRE.FindAllStringSubmatch(content, -1) {
			out = append(out, m[1])
		}
		for _, m := range jsRequireRE.FindAllStringSubmatch(content, -1) {
			out = append(out, m[1])
		}
	case ".py":
		for _, m := range pyFromRE.FindAllStringSubmatch(content, -1) {
			out = append(out, m[1])
		}
		for _, m := range pyImportRE.FindAllStringSubmatch(content, -1) {
			out = append(out, m[1])
		}
	case ".rs":
		for _, m := range rsModRE2.FindAllStringSubmatch(content, -1) {
			out = append(out, "mod:"+m[1])
		}
		for _, m := range rsUseRE.FindAllStringSubmatch(content, -1) {
			out = append(out, "crate:"+m[1])
		}
	case ".dart":
		for _, m := range dartImportRE.FindAllStringSubmatch(content, -1) {
			out = append(out, m[1])
		}
	case ".java":
		for _, m := range javaImportRE.FindAllStringSubmatch(content, -1) {
			out = append(out, m[1])
		}
	}
	return out
}

var jsExtCandidates = []string{
	"", ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".mts", ".cts",
	"/index.js", "/index.ts", "/index.tsx", "/index.jsx", "/index.mjs", "/index.cjs",
}

func resolveImport(selfRel, spec, goModPath, dartPkgName string, fileSet map[string]bool, goByDir map[string][]string) string {
	fromDir := path.Dir(selfRel)
	if fromDir == "." {
		fromDir = ""
	}
	ext := strings.ToLower(path.Ext(selfRel))

	switch ext {
	case ".go":
		var relDir string
		if spec == "." || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
			relDir = path.Clean(path.Join(fromDir, spec))
		} else if goModPath != "" && (spec == goModPath || strings.HasPrefix(spec, goModPath+"/")) {
			relDir = strings.TrimPrefix(spec, goModPath)
			relDir = strings.TrimPrefix(relDir, "/")
		} else {
			return ""
		}
		if relDir == "." {
			relDir = ""
		}
		if files := goByDir[relDir]; len(files) > 0 {
			for _, f := range files {
				if !strings.HasSuffix(f, "_test.go") {
					return f
				}
			}
			return files[0]
		}
		return ""

	case ".py":
		baseDir := fromDir
		rest := spec
		if strings.HasPrefix(spec, ".") {
			dots := 0
			for dots < len(spec) && spec[dots] == '.' {
				dots++
			}
			for i := 1; i < dots; i++ {
				baseDir = path.Dir(baseDir)
				if baseDir == "." {
					baseDir = ""
				}
			}
			rest = spec[dots:]
		} else {
			baseDir = ""
		}
		modPath := strings.ReplaceAll(rest, ".", "/")
		candidates := []string{
			path.Clean(path.Join(baseDir, modPath+".py")),
			path.Clean(path.Join(baseDir, modPath, "__init__.py")),
		}
		for _, c := range candidates {
			if fileSet[c] {
				return c
			}
		}
		return ""

	case ".rs":
		if strings.HasPrefix(spec, "mod:") {
			name := strings.TrimPrefix(spec, "mod:")
			for _, c := range []string{
				path.Clean(path.Join(fromDir, name+".rs")),
				path.Clean(path.Join(fromDir, name, "mod.rs")),
			} {
				if fileSet[c] {
					return c
				}
			}
		} else if strings.HasPrefix(spec, "crate:") {
			segs := strings.Split(strings.TrimPrefix(spec, "crate:"), "::")
			if len(segs) > 0 {
				for _, prefix := range []string{"src", ""} {
					for k := len(segs); k >= 1; k-- {
						sub := path.Join(append([]string{prefix}, segs[:k]...)...)
						for _, c := range []string{sub + ".rs", path.Join(sub, "mod.rs")} {
							c = path.Clean(c)
							if fileSet[c] {
								return c
							}
						}
					}
				}
			}
		}
		return ""

	case ".dart":
		if strings.HasPrefix(spec, "dart:") {
			return ""
		}
		if strings.HasPrefix(spec, "package:") {
			rest := strings.TrimPrefix(spec, "package:")
			slash := strings.IndexByte(rest, '/')
			if slash <= 0 || dartPkgName == "" || rest[:slash] != dartPkgName {
				return ""
			}
			c := path.Clean(path.Join("lib", rest[slash+1:]))
			if fileSet[c] {
				return c
			}
			return ""
		}
		c := path.Clean(path.Join(fromDir, spec))
		if fileSet[c] {
			return c
		}
		return ""

	case ".java":
		relPath := strings.ReplaceAll(spec, ".", "/") + ".java"
		for f := range fileSet {
			if strings.HasSuffix(f, "/"+relPath) || f == relPath {
				return f
			}
		}
		return ""

	default:
		if !strings.HasPrefix(spec, ".") {
			return ""
		}
		joined := path.Clean(path.Join(fromDir, spec))
		for _, candExt := range jsExtCandidates {
			c := joined + candExt
			if fileSet[c] {
				return c
			}
		}
		return ""
	}
}
