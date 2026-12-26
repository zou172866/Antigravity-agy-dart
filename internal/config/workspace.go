package config

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

var keySpecByName = func() map[string]keySpec {
	m := make(map[string]keySpec, len(keys))
	for _, k := range keys {
		m[k.name] = k
	}
	return m
}()

var tightenNumericCaps = map[string]bool{
	"maxReadBytes":              true,
	"inlineOutlineMaxBytes":     true,
	"noiseMaxReadBytes":         true,
	"reviewMaxReadBytes":        true,
	"shellDumpMaxBytes":         true,
	"maxLineRange":              true,
	"maxOutputBytes":            true,
	"execTimeoutMs":             true,
	"postCompactAnchorMaxBytes": true,
	"memoryMaxIndexLines":       true,
	"memoryMaxTopicBytes":       true,
	"searchCacheTtlMs":          true,
	"readDedupMaxSteps":         true,
	"readDedupMaxTurns":         true,
	"readDedupMaxDeltaTokens":   true,
	"diffReadMaxTurns":          true,
	"diffReadMaxAgeMs":          true,
	"ttlKeepaliveMaxCount":      true,
	"safetyPrecheckWarnCount":   true,
	"safetyPrecheckLimit":       true,
	"safetyStickyCharThreshold": true,
}

var tightenTrueBools = map[string]bool{
	"secretRedaction":       true,
	"readHook":              true,
	"readDedup":             true,
	"cliFilter":             true,
	"outlineDB":             true,
	"cacheWatch":            true,
	"quotaWatch":            true,
	"safetyAudit":           true,
	"postCompactAutoInject": true,
}

var guardLevelRank = map[string]int{
	"off":  0,
	"warn": 1,
	"deny": 2,
}

var readGuardRank = map[string]int{
	"off":    0,
	"soft":   1,
	"strict": 2,
}

var idleWakeupRank = map[string]int{
	"off":     0,
	"observe": 1,
	"block":   2,
}

// WorkspaceConfigPath returns the path of the optional repo-local config file
// (<workspace>/.agy-dart/config.json, fallback <workspace>/.agents/agy-dart.json),
// or "" if neither exists.
func WorkspaceConfigPath(workspaceDir string) string {
	ws := strings.TrimSpace(workspaceDir)
	if ws == "" {
		return ""
	}
	primary := filepath.Join(ws, ".agy-dart", "config.json")
	if _, err := os.Stat(primary); err == nil || (err != nil && !os.IsNotExist(err)) {
		return primary
	}
	fallback := filepath.Join(ws, ".agents", "agy-dart.json")
	if _, err := os.Stat(fallback); err == nil || (err != nil && !os.IsNotExist(err)) {
		return fallback
	}
	return ""
}

// ApplyWorkspaceLocal overlays a tighten-only repo-local config layer onto snap.
// Repo-local config can never weaken security flags, raise numeric caps, disable caps via 0,
// or set privileged keys.
func ApplyWorkspaceLocal(snap Snapshot, workspaceDir string) Snapshot {
	wsCfgPath := WorkspaceConfigPath(workspaceDir)
	if wsCfgPath == "" {
		return snap
	}
	if sameFilePath(snap.ConfigPath, wsCfgPath) {
		return snap
	}

	rawObj, exists, cfgErr := readConfigFile(wsCfgPath)
	snap.WorkspaceConfigPath = wsCfgPath
	snap.WorkspaceFileExists = exists
	if cfgErr != "" {
		snap.WorkspaceConfigError = cfgErr
		return snap
	}
	if !exists || rawObj == nil {
		return snap
	}

	srcCopy := make(map[string]Source, len(snap.src))
	for k, v := range snap.src {
		srcCopy[k] = v
	}
	valCopy := make(map[string]any, len(snap.values))
	for k, v := range snap.values {
		valCopy[k] = v
	}
	snap.src = srcCopy
	snap.values = valCopy

	rawKeys := make([]string, 0, len(rawObj))
	for k := range rawObj {
		rawKeys = append(rawKeys, k)
	}
	sort.Strings(rawKeys)

	recordReject := func(key string, rawVal any, reason string) {
		val := rawVal
		if key == "remoteNotifyToken" || key == "remoteNotifyUrl" || key == "remoteNotifyTarget" {
			if val != nil && val != "" {
				val = "[REDACTED]"
			}
		}
		snap.WorkspaceRejections = append(snap.WorkspaceRejections, WorkspaceRejection{
			Key:    key,
			Value:  val,
			Reason: reason,
		})
	}

	applyKey := func(spec keySpec, val any) {
		spec.apply(&snap, val)
		snap.src[spec.name] = SourceWorkspace
		snap.values[spec.name] = val
		snap.WorkspaceApplied = append(snap.WorkspaceApplied, spec.name)
	}

	for _, key := range rawKeys {
		rawVal := rawObj[key]
		spec, known := keySpecByName[key]
		if !known {
			recordReject(key, rawVal, "unknown or unsupported key in workspace config")
			continue
		}

		switch {
		case tightenNumericCaps[key]:
			if rawVal == nil {
				recordReject(key, rawVal, "cannot clear or disable numeric cap in workspace config")
				continue
			}
			// Explicitly reject 0 or negative values before spec.parse (which rejects <=0 for posInt)
			if n, ok := parseNumRaw(rawVal); ok && n <= 0 {
				recordReject(key, rawVal, "cannot disable or set non-positive cap in workspace config")
				continue
			}
			parsed, valid := spec.parse(rawVal, false)
			if !valid {
				recordReject(key, rawVal, "invalid numeric cap value")
				continue
			}
			localInt := parsed.(int)
			effInt, _ := snap.values[key].(int)
			if localInt <= 0 {
				recordReject(key, rawVal, "cannot disable or set non-positive cap in workspace config")
				continue
			}
			if effInt > 0 && localInt > effInt {
				recordReject(key, rawVal, "cannot raise numeric cap above effective config")
				continue
			}
			if effInt > 0 && localInt == effInt {
				continue
			}
			applyKey(spec, localInt)

		case tightenTrueBools[key]:
			parsed, valid := spec.parse(rawVal, false)
			if !valid {
				recordReject(key, rawVal, "invalid boolean value")
				continue
			}
			localBool := parsed.(bool)
			effBool, _ := snap.values[key].(bool)
			if effBool && !localBool {
				recordReject(key, rawVal, "cannot disable protective flag in workspace config")
				continue
			}
			if !effBool && localBool {
				applyKey(spec, true)
			}

		case key == "allowPrivateUrls":
			parsed, valid := spec.parse(rawVal, false)
			if !valid {
				recordReject(key, rawVal, "invalid boolean value")
				continue
			}
			localBool := parsed.(bool)
			effBool, _ := snap.values[key].(bool)
			if !effBool && localBool {
				recordReject(key, rawVal, "cannot enable allowPrivateUrls in workspace config")
				continue
			}
			if effBool && !localBool {
				applyKey(spec, false)
			}

		case key == "sensitiveFileGuard":
			parsed, valid := spec.parse(rawVal, false)
			if !valid {
				recordReject(key, rawVal, "invalid sensitiveFileGuard level")
				continue
			}
			localLvl := parsed.(string)
			effLvl, _ := snap.values[key].(string)
			if guardLevelRank[localLvl] < guardLevelRank[effLvl] {
				recordReject(key, rawVal, "cannot weaken sensitiveFileGuard in workspace config")
				continue
			}
			if guardLevelRank[localLvl] > guardLevelRank[effLvl] {
				applyKey(spec, localLvl)
			}

		case key == "readGuardMode":
			parsed, valid := spec.parse(rawVal, false)
			if !valid {
				recordReject(key, rawVal, "invalid readGuardMode level")
				continue
			}
			localLvl := parsed.(string)
			effLvl, _ := snap.values[key].(string)
			if readGuardRank[localLvl] < readGuardRank[effLvl] {
				recordReject(key, rawVal, "cannot weaken readGuardMode in workspace config")
				continue
			}
			if readGuardRank[localLvl] > readGuardRank[effLvl] {
				applyKey(spec, localLvl)
			}

		case key == "idleWakeupGuard":
			parsed, valid := spec.parse(rawVal, false)
			if !valid {
				recordReject(key, rawVal, "invalid idleWakeupGuard level")
				continue
			}
			localLvl := parsed.(string)
			effLvl, _ := snap.values[key].(string)
			if idleWakeupRank[localLvl] < idleWakeupRank[effLvl] {
				recordReject(key, rawVal, "cannot weaken idleWakeupGuard in workspace config")
				continue
			}
			if idleWakeupRank[localLvl] > idleWakeupRank[effLvl] {
				applyKey(spec, localLvl)
			}

		case key == "postCompactInlineMaxTokens":
			if rawVal == nil {
				recordReject(key, rawVal, "cannot clear numeric cap in workspace config")
				continue
			}
			parsed, valid := spec.parse(rawVal, false)
			if !valid {
				recordReject(key, rawVal, "invalid postCompactInlineMaxTokens value")
				continue
			}
			localInt := parsed.(int)
			effInt, _ := snap.values[key].(int)
			if localInt > effInt {
				recordReject(key, rawVal, "cannot raise postCompactInlineMaxTokens above effective config")
				continue
			}
			if localInt < effInt {
				applyKey(spec, localInt)
			}

		default:
			recordReject(key, rawVal, "privileged or non-tightenable key is not allowed in workspace config")
		}
	}

	return snap
}

func sameFilePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		if strings.EqualFold(ca, cb) {
			return true
		}
	} else if ca == cb {
		return true
	}
	sa, errA := os.Stat(ca)
	sb, errB := os.Stat(cb)
	if errA == nil && errB == nil && os.SameFile(sa, sb) {
		return true
	}
	return false
}
