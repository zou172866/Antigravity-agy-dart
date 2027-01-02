package store

import (
	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
)

//go:embed categories.json
var categoryData []byte
var categoryExtensions = sync.OnceValue(func() map[string][]string {
	var m map[string][]string
	if err := json.Unmarshal(categoryData, &m); err != nil {
		panic(err)
	}
	return m
})

var defaultActiveCategories = []string{"images", "documents", "models3d", "music", "video", "archives"}

type Preferences struct {
	Paused             bool
	CutoffSource       string
	Categories, Custom []string
	Config             config.Snapshot
}

func settingsSuffix(sess identity.SessionID) string {
	if sess == "all" || sess == "lifetime" || sess == "" {
		return ":global"
	}
	return ":session:" + string(sess)
}

// Keep the v1 keys. One indexed query supplies a consistent view even when
// a different process changes the scope or exemptions at the same time.
func (q Q) Preferences(sess identity.SessionID, cfg config.Snapshot) (Preferences, error) {
	p := Preferences{Categories: slices.Clone(defaultActiveCategories), Custom: []string{}, CutoffSource: cfg.SourceOf("maxReadBytes").String(), Config: cfg}
	suffix := settingsSuffix(sess)
	keys := []string{"cutoff", "paused", "cli_filter", "read_dedup", "custom_exempt_ext", "exempt_categories", "exempt_ext"}
	suffixes := []string{suffix}
	if suffix != ":global" {
		if sess != "app" {
			suffixes = append(suffixes, ":session:app")
		}
		suffixes = append(suffixes, ":global")
	}
	var args []any
	for _, s := range suffixes {
		for _, k := range keys {
			args = append(args, k+s)
		}
	}
	args = append(args, "auto_update:install", "auto_update:enabled")
	vals := map[string]string{}
	if q.qe != nil {
		rows, err := q.qe.Query("SELECT key,value FROM meta WHERE key IN (?"+strings.Repeat(",?", len(args)-1)+")", args...)
		if err != nil {
			return p, err
		}
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				return p, err
			}
			vals[k] = v
		}
		if err := rows.Err(); err != nil {
			return p, err
		}
	}
	get := func(key string) string {
		for _, s := range suffixes {
			if key == "cutoff" && s == ":global" && cfg.SourceOf("maxReadBytes") >= config.SourceFile {
				break
			}
			if v, ok := vals[key+s]; ok {
				return v
			}
		}
		return ""
	}
	p.Paused, _ = strconv.ParseBool(get("paused"))
	if n, err := strconv.Atoi(get("cutoff")); err == nil && n >= 0 && cfg.SourceOf("maxReadBytes") < config.SourceWorkspace {
		p.Config.MaxReadBytes = n
		p.CutoffSource = "sqlite"
	}
	if v, err := strconv.ParseBool(get("read_dedup")); err == nil {
		p.Config.ReadDedup = cfg.ReadDedup && v
	}
	if v, err := strconv.ParseBool(get("cli_filter")); err == nil {
		p.Config.CLIFilter = cfg.CLIFilter && v
	}
	install := vals["auto_update:install"]
	if strings.HasPrefix(strings.TrimSpace(install), "{") {
		install = vals["auto_update:enabled"]
	}
	if v, err := strconv.ParseBool(install); err == nil && cfg.SourceOf("autoUpdateInstall") < config.SourceEnvLegacy {
		p.Config.AutoUpdateInstall = v
	}
	p.Config.AutoUpdateInstall = p.Config.AutoUpdateInstall && cfg.AutoUpdateCheck
	if p.Paused {
		p.Config.CLIFilter = false
		p.Config.ReadDedup = false
		p.Config.DiffRead = false
	}
	if v := get("custom_exempt_ext"); v != "" {
		if err := json.Unmarshal([]byte(v), &p.Custom); err != nil {
			return p, err
		}
		if p.Custom == nil {
			p.Custom = []string{}
		}
	}
	if v := get("exempt_categories"); v != "" {
		if err := json.Unmarshal([]byte(v), &p.Categories); err != nil {
			return p, err
		}
		if p.Categories == nil {
			p.Categories = []string{}
		}
	}
	if cfg.SourceOf("exemptExtensions") < config.SourceEnvLegacy {
		var exts []string
		if v := get("exempt_ext"); v != "" {
			if err := json.Unmarshal([]byte(v), &exts); err != nil {
				return p, err
			}
		} else {
			exts = p.extensions()
		}
		p.Config.ExemptExtensions = append(slices.Clone(cfg.ExemptExtensions), exts...)
	}
	return p, nil
}

func (p Preferences) extensions() []string {
	out := append([]string{}, p.Custom...)
	for _, id := range p.Categories {
		out = append(out, categoryExtensions()[id]...)
	}
	return out
}

// Save only the edited preference. Never replace unrelated session overrides.
func (q Q) SavePreference(sess identity.SessionID, key string, value any) error {
	suffix := settingsSuffix(sess)
	if key == "auto_update:install" {
		suffix = ""
		// Some Go databases use this v1 boolean key for the installation receipt.
		old, _, err := GetMeta(q, raw(key))
		if err != nil {
			return err
		}
		if strings.HasPrefix(strings.TrimSpace(old), "{") {
			key = "auto_update:enabled"
		}
	}
	if suffix == ":global" {
		for _, id := range []string{"app", "default"} {
			if err := DelMeta(q, raw(key+":session:"+id)); err != nil {
				return err
			}
		}
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return SetMeta(q, raw(key+suffix), string(encoded))
}

func (q Q) SetExemptions(sess identity.SessionID, p Preferences, action, ext string) error {
	ext = strings.ToLower(strings.TrimSpace(ext))
	switch action {
	case "reset":
		p.Categories = slices.Clone(defaultActiveCategories)
		p.Custom = []string{}
	case "toggleCategory":
		if _, ok := categoryExtensions()[ext]; !ok {
			return errors.New("unknown extension category")
		}
		if i := slices.Index(p.Categories, ext); i >= 0 {
			p.Categories = slices.Delete(p.Categories, i, i+1)
		} else {
			p.Categories = append(p.Categories, ext)
		}
	case "add", "remove":
		ext = "." + strings.TrimPrefix(ext, ".")
		if len(ext) < 2 || len(ext) > 33 || strings.ContainsAny(ext, "*?/\\ \t\r\n") {
			return errors.New("invalid file extension")
		}
		i := slices.Index(p.Custom, ext)
		if action == "remove" && i >= 0 {
			p.Custom = slices.Delete(p.Custom, i, i+1)
		}
		if action == "add" && i < 0 {
			p.Custom = append(p.Custom, ext)
		}
	default:
		return errors.New("invalid exemption action")
	}
	if err := q.SavePreference(sess, "custom_exempt_ext", p.Custom); err != nil {
		return err
	}
	if err := q.SavePreference(sess, "exempt_categories", p.Categories); err != nil {
		return err
	}
	return q.SavePreference(sess, "exempt_ext", p.extensions())
}
