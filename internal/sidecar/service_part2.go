package sidecar

import (
	"agy-dart/internal/identity"
	"agy-dart/internal/notify"
	"agy-dart/internal/store"
	"agy-dart/internal/update"
	"agy-dart/internal/watchdog"
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Service) handleWatchdogAction(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "action", "conversationId"); err != nil {
		return nil, err
	}
	action := strField(data, "action")
	if action == "" {
		return nil, badRequest("action is required")
	}

	ua := watchdog.UserAction{
		Kind:           watchdog.UserActionKind(action),
		ConversationID: identity.ConvID(strField(data, "conversationId")),
	}

	switch ua.Kind {
	case watchdog.ActionSetUIAppearance:
		if err := validateStringFields(data, "themeMode", "theme", "palette", "effectiveTheme"); err != nil {
			return nil, err
		}
		hasThemeMode := data["themeMode"] != nil
		hasTheme := data["theme"] != nil
		hasPalette := data["palette"] != nil
		if !hasThemeMode && !hasTheme && !hasPalette {
			return nil, badRequest("Expected at least one of 'themeMode' or 'palette'")
		}
		app := s.currentUIAppearance()
		if hasThemeMode {
			tm := strings.ToLower(strField(data, "themeMode"))
			if !validUIThemeModes[tm] {
				return nil, badRequest("Invalid 'themeMode' value: expected one of auto, light, mocha")
			}
			app.Theme = tm
		} else if hasTheme {
			tm := strings.ToLower(strField(data, "theme"))
			if !validUIThemeModes[tm] {
				return nil, badRequest("Invalid 'theme' value: expected one of auto, light, mocha")
			}
			app.Theme = tm
		}
		if hasPalette {
			pal := strings.ToLower(strField(data, "palette"))
			if !validUIPalettes[pal] {
				return nil, badRequest("Invalid 'palette' value: expected a supported palette")
			}
			app.Palette = pal
		}
		if data["effectiveTheme"] != nil {
			eff := strings.ToLower(strField(data, "effectiveTheme"))
			if !validEffectiveThemes[eff] {
				return nil, badRequest("Invalid 'effectiveTheme' value: expected 'light' or 'mocha'")
			}
		}
		ua.UIAppearance = &app
		if s.deps.Watchdog == nil {
			return map[string]any{
				"ok":     true,
				"action": action,
				"uiAppearance": map[string]any{
					"themeMode": app.Theme,
					"palette":   app.Palette,
					"source":    "sqlite",
				},
			}, nil
		}
		if _, err := s.deps.Watchdog.Act(ctx, ua); err != nil {
			return nil, err
		}
		if s.deps.Popout != nil {
			eff := strings.ToLower(strField(data, "effectiveTheme"))
			if eff == "" && validEffectiveThemes[app.Theme] {
				eff = app.Theme
			}
			s.deps.Popout.SyncAppearance(eff, app.Palette, "", true)
		}
		return map[string]any{
			"ok": true,
			"uiAppearance": map[string]any{
				"themeMode": app.Theme,
				"palette":   app.Palette,
				"source":    "sqlite",
			},
		}, nil

	case watchdog.ActionSetUILang:
		if err := validateStringFields(data, "lang"); err != nil {
			return nil, err
		}
		lang := strings.ToLower(strField(data, "lang"))
		if lang != "zh" && lang != "en" {
			return nil, badRequest("Invalid 'lang' value: expected 'zh' or 'en'")
		}
		app := s.currentUIAppearance()
		app.Lang = lang
		ua.UIAppearance = &app
		if s.deps.Watchdog == nil {
			if s.deps.Popout != nil {
				s.deps.Popout.SyncAppearance("", "", lang, true)
			}
			return map[string]any{"ok": true, "action": action, "uiLang": lang}, nil
		}
		if _, err := s.deps.Watchdog.Act(ctx, ua); err != nil {
			return nil, err
		}
		if s.deps.Popout != nil {
			s.deps.Popout.SyncAppearance("", "", lang, true)
		}
		return map[string]any{
			"ok":           true,
			"uiLang":       lang,
			"uiLangSource": "sqlite",
		}, nil

	case watchdog.ActionSetGlobalKA:
		if rawMax, exists := data["maxCount"]; exists {
			n, err := parseStrictKeepaliveInt(rawMax, 0, 20, "Invalid 'maxCount' value: expected integer between 0 and 20")
			if err != nil {
				return nil, err
			}
			ua.MaxCount = &n
		}
		if rawEnabled, exists := data["enabled"]; exists {
			if rawEnabled == nil {
				return nil, badRequest("Field 'enabled' must be a boolean")
			}
			en, _, err := boolField(data, "enabled")
			if err != nil {
				return nil, err
			}
			ua.Enabled = &en
		}
		if s.deps.Watchdog == nil {
			maxVal := 0
			if ua.MaxCount != nil {
				maxVal = *ua.MaxCount
			}
			return map[string]any{"ok": true, "action": action, "globalTtlKeepaliveMaxCount": maxVal}, nil
		}
		if _, err := s.deps.Watchdog.Act(ctx, ua); err != nil {
			return nil, badRequest(err.Error())
		}
		snap := s.deps.Watchdog.Snapshot()
		return map[string]any{
			"ok":                         true,
			"action":                     action,
			"globalTtlKeepaliveMaxCount": snap.GlobalKeepaliveMax,
		}, nil

	case watchdog.ActionSetTTLKeepalive:
		rawConv := strField(data, "conversationId")
		if rawConv != "" && !isReservedIslandConvID(rawConv) && !isSafeConvIDValue(rawConv) {
			return nil, badRequest("Invalid 'conversationId' value")
		}
		if rawEnabled, exists := data["enabled"]; exists {
			if rawEnabled == nil {
				return nil, badRequest("Field 'enabled' must be a boolean")
			}
			en, _, err := boolField(data, "enabled")
			if err != nil {
				return nil, err
			}
			ua.Enabled = &en
		}
		if rawMax, exists := data["maxCount"]; exists {
			n, err := parseStrictKeepaliveInt(rawMax, 1, 20, "Invalid 'maxCount' value: expected integer between 1 and 20")
			if err != nil {
				return nil, err
			}
			ua.MaxCount = &n
		}
		if rawInterval, exists := data["intervalSec"]; exists {
			if rawInterval == nil {
				zero := 0
				ua.IntervalSec = &zero
			} else {
				n, err := parseStrictKeepaliveInterval(rawInterval)
				if err != nil {
					return nil, err
				}
				ua.IntervalSec = &n
			}
		}
		if fg, hasFg, err := boolField(data, "followGlobal"); err != nil {
			return nil, err
		} else if hasFg {
			ua.FollowGlobal = fg
		}
		if rc, hasRc, err := boolField(data, "resetCount"); err != nil {
			return nil, err
		} else if hasRc {
			ua.ResetCount = rc
		}
		if s.deps.Watchdog == nil {
			return map[string]any{"ok": true, "action": action, "conversationId": string(ua.ConversationID)}, nil
		}
		res, err := s.deps.Watchdog.Act(ctx, ua)
		if err != nil {
			return nil, badRequest(err.Error())
		}
		ka := s.deps.Watchdog.KeepaliveInfo(res.ConversationID)
		return map[string]any{
			"ok":                      true,
			"action":                  action,
			"conversationId":          string(res.ConversationID),
			"isCustomOverride":        ka.IsCustomOverride,
			"ttlKeepaliveEnabled":     ka.Enabled,
			"ttlKeepaliveMaxCount":    ka.MaxCount,
			"ttlKeepaliveIntervalSec": ka.IntervalSec,
		}, nil
	}

	if s.deps.Watchdog == nil {
		return map[string]any{"ok": true, "action": action}, nil
	}
	return s.deps.Watchdog.Act(ctx, ua)
}

func parseStrictKeepaliveInt(raw any, minVal, maxVal int, errMsg string) (int, error) {
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return 0, badRequest(errMsg)
		}
		n := int(v)
		if n < minVal || n > maxVal {
			return 0, badRequest(errMsg)
		}
		return n, nil
	case int:
		if v < minVal || v > maxVal {
			return 0, badRequest(errMsg)
		}
		return v, nil
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, badRequest(errMsg)
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < minVal || n > maxVal {
			return 0, badRequest(errMsg)
		}
		return n, nil
	default:
		return 0, badRequest(errMsg)
	}
}

func parseStrictKeepaliveInterval(raw any) (int, error) {
	const errMsg = "Invalid 'intervalSec' value: expected 0 (auto), integer between 60 and 3600, or null"
	n, err := parseStrictKeepaliveInt(raw, 0, 3600, errMsg)
	if err != nil {
		return 0, err
	}
	if n != 0 && n < 60 {
		return 0, badRequest(errMsg)
	}
	return n, nil
}

func (s *Service) handleRemoteNotify(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "action", "channel", "webhook", "url"); err != nil {
		return nil, err
	}
	if strField(data, "action") == "test" {
		rn := notify.NewRemote(notify.RemoteConfig{
			Enabled: true,
			Channel: notify.Channel(strField(data, "channel")),
			URL:     strField(data, "url"),
		}, false)
		if err := rn.TestSend(ctx); err != nil {
			return nil, badRequest(err.Error())
		}
		return map[string]any{"ok": true, "tested": true}, nil
	}
	if s.deps.DB != nil {
		cfg := store.RemoteNotifyConfig{
			Enabled:   true,
			Channel:   strField(data, "channel"),
			Webhook:   strField(data, "webhook"),
			UpdatedTs: time.Now().UnixMilli(),
		}
		_ = store.SetMeta(s.deps.DB.Q, store.KeyRemoteNotifyConfig(), cfg)
	}
	return map[string]any{"ok": true}, nil
}

func (s *Service) handleStarPrompt(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "state", "action"); err != nil {
		return nil, err
	}
	state := strField(data, "state")
	if state == "" {
		state = strField(data, "action")
	}
	if state == "" {
		state = "dismissed"
	}
	if s.deps.DB != nil {
		_ = store.SetMeta(s.deps.DB.Q, store.KeyStarPrompt(), store.StarPromptState{
			State:     state,
			UpdatedTs: time.Now().UnixMilli(),
		})
	}
	return map[string]any{"ok": true, "state": state}, nil
}

func (s *Service) handlePopout(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "action", "theme", "palette", "lang", "browser"); err != nil {
		return nil, err
	}
	if s.deps.Popout == nil {
		return PopoutStatus{OK: false, Error: "popout unavailable"}, nil
	}
	action := strings.ToLower(strField(data, "action"))
	var enabledPtr *bool
	switch action {
	case "setalwaysontop", "setshowquota", "sethostonly", "setautolaunch":
		en, hasEn, err := strictBoolField(data, "enabled")
		if err != nil {
			return nil, err
		}
		if !hasEn {
			return nil, badRequest("Field 'enabled' must be a boolean")
		}
		enabledPtr = &en
	}
	var pinPtr *bool
	if v, ok, err := boolField(data, "alwaysOnTop"); err != nil {
		return nil, err
	} else if ok {
		pinPtr = &v
	}
	res := s.deps.Popout.Handle(ctx, PopoutRequest{
		Action:      strField(data, "action"),
		Enabled:     enabledPtr,
		AlwaysOnTop: pinPtr,
		Theme:       strField(data, "theme"),
		Palette:     strField(data, "palette"),
		Lang:        strField(data, "lang"),
		Browser:     strField(data, "browser"),
	})
	if !res.OK {
		return nil, badRequest(res.Error)
	}
	return res, nil
}

func (s *Service) handleAutoUpdate(_ context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "source"); err != nil {
		return nil, err
	}
	enabled, _, err := boolField(data, "enabled")
	if err != nil {
		return nil, err
	}
	if s.deps.DB != nil {
		_ = store.SetMeta(s.deps.DB.Q, store.KeyAutoUpdateState(), store.AutoUpdateState{
			LastCheckTs: time.Now().UnixMilli(),
			Status:      fmt.Sprintf("enabled=%v", enabled),
		})
	}
	return map[string]any{"ok": true, "enabled": enabled}, nil
}

func (s *Service) handleUpdate(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "source", "version"); err != nil {
		return nil, err
	}
	if s.deps.Update == nil {
		return map[string]any{"ok": false, "error": "updater unavailable"}, nil
	}
	rel, err := s.deps.Update.Check(ctx, update.Source(strField(data, "source")))
	if err != nil {
		return nil, err
	}
	if err := s.deps.Update.Apply(ctx, rel); err != nil {
		return nil, err
	}
	if s.deps.OnRestart != nil {
		s.deps.OnRestart()
	}
	return map[string]any{"ok": true, "updated": true, "version": rel.Version}, nil
}
