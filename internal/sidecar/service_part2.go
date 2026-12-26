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
			return WatchdogUIAppearanceResponse{
				OK:     true,
				Action: action,
				UIAppearance: UIAppearancePayload{
					ThemeMode: app.Theme,
					Palette:   app.Palette,
					Source:    "sqlite",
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
		return WatchdogUIAppearanceResponse{
			OK: true,
			UIAppearance: UIAppearancePayload{
				ThemeMode: app.Theme,
				Palette:   app.Palette,
				Source:    "sqlite",
			},
		}, nil

	case watchdog.ActionSetUILang:
		if err := validateStringFields(data, "lang"); err != nil {
			return nil, err
		}
		lang := strings.ToLower(strField(data, "lang"))
		if !validUILocales[lang] {
			return nil, badRequest("Invalid 'lang' value: expected 'zh' or 'en'")
		}
		app := s.currentUIAppearance()
		app.Lang = lang
		ua.UIAppearance = &app
		if s.deps.Watchdog == nil {
			if s.deps.Popout != nil {
				s.deps.Popout.SyncAppearance("", "", lang, true)
			}
			return WatchdogUILangResponse{OK: true, Action: action, UILang: lang}, nil
		}
		if _, err := s.deps.Watchdog.Act(ctx, ua); err != nil {
			return nil, err
		}
		if s.deps.Popout != nil {
			s.deps.Popout.SyncAppearance("", "", lang, true)
		}
		return WatchdogUILangResponse{
			OK:           true,
			UILang:       lang,
			UILangSource: "sqlite",
		}, nil

	case watchdog.ActionResetTTLKeepalive, watchdog.ActionResetTTLKeepaliveOverride:
		if !isAllowedKeepaliveConvID(strField(data, "conversationId")) {
			return nil, badRequest("Invalid 'conversationId' value")
		}
		if s.deps.Watchdog == nil {
			return WatchdogKeepaliveResponse{OK: true, Action: action, ConversationID: string(ua.ConversationID)}, nil
		}
		res, err := s.deps.Watchdog.Act(ctx, ua)
		if err != nil {
			return nil, badRequest(err.Error())
		}
		ka := s.deps.Watchdog.KeepaliveInfo(res.ConversationID)
		isCustom := ka.IsCustomOverride
		kaEn := ka.Enabled
		kaMax := ka.MaxCount
		kaIv := ka.IntervalSec
		return WatchdogKeepaliveResponse{
			OK:                      true,
			Action:                  action,
			ConversationID:          string(res.ConversationID),
			IsCustomOverride:        &isCustom,
			TTLKeepaliveEnabled:     &kaEn,
			TTLKeepaliveMaxCount:    &kaMax,
			TTLKeepaliveIntervalSec: &kaIv,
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
			if ua.Enabled != nil && !*ua.Enabled {
				maxVal = 0
			} else if ua.MaxCount != nil {
				maxVal = *ua.MaxCount
			} else if ua.Enabled != nil && *ua.Enabled {
				maxVal = 1
			}
			return WatchdogGlobalKeepaliveResponse{
				OK:                         true,
				Action:                     action,
				GlobalTtlKeepaliveMaxCount: maxVal,
			}, nil
		}
		if _, err := s.deps.Watchdog.Act(ctx, ua); err != nil {
			return nil, badRequest(err.Error())
		}
		snap := s.deps.Watchdog.Snapshot()
		return WatchdogGlobalKeepaliveResponse{
			OK:                         true,
			Action:                     action,
			GlobalTtlKeepaliveMaxCount: snap.GlobalKeepaliveMax,
		}, nil

	case watchdog.ActionSetTTLKeepalive:
		if !isAllowedKeepaliveConvID(strField(data, "conversationId")) {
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
			return WatchdogKeepaliveResponse{OK: true, Action: action, ConversationID: string(ua.ConversationID)}, nil
		}
		res, err := s.deps.Watchdog.Act(ctx, ua)
		if err != nil {
			return nil, badRequest(err.Error())
		}
		ka := s.deps.Watchdog.KeepaliveInfo(res.ConversationID)
		isCustom := ka.IsCustomOverride
		kaEn := ka.Enabled
		kaMax := ka.MaxCount
		kaIv := ka.IntervalSec
		return WatchdogKeepaliveResponse{
			OK:                      true,
			Action:                  action,
			ConversationID:          string(res.ConversationID),
			IsCustomOverride:        &isCustom,
			TTLKeepaliveEnabled:     &kaEn,
			TTLKeepaliveMaxCount:    &kaMax,
			TTLKeepaliveIntervalSec: &kaIv,
		}, nil
	case watchdog.ActionSetDesktopNotify:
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

	case watchdog.ActionSnooze:
		if rawSnooze, exists := data["snoozeSec"]; exists && rawSnooze != nil {
			n, err := parseStrictKeepaliveInt(rawSnooze, 0, 86400, "Invalid 'snoozeSec' value: expected integer between 0 and 86400")
			if err != nil {
				return nil, err
			}
			ua.SnoozeSec = n
		}

	case watchdog.ActionSetConvKeepalive:
		if !isAllowedConvKeepaliveID(strField(data, "conversationId")) {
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
		if rawMax, exists := data["maxCount"]; exists && rawMax != nil {
			n, err := parseStrictKeepaliveInt(rawMax, 0, 20, "Invalid 'maxCount' value: expected integer between 0 and 20")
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

	case watchdog.ActionFocus:
		if skip, hasSkip, err := boolField(data, "skipOSFocus"); err != nil {
			return nil, err
		} else if hasSkip {
			ua.SkipOSFocus = skip
		}
	}

	if s.deps.Watchdog == nil {
		return WatchdogFallbackActionResponse{OK: true, Action: action}, nil
	}
	return s.deps.Watchdog.Act(ctx, ua)
}

func isAllowedKeepaliveConvID(rawConv string) bool {
	lowConv := strings.ToLower(strings.TrimSpace(rawConv))
	if lowConv == "" || lowConv == "default" || lowConv == "__unbound__" {
		return true
	}
	return !isReservedIslandConvID(rawConv) && isSafeConvIDValue(rawConv)
}

func isAllowedConvKeepaliveID(rawConv string) bool {
	trimmed := strings.TrimSpace(rawConv)
	if trimmed == "" || strings.EqualFold(trimmed, "default") {
		return false
	}
	return isAllowedKeepaliveConvID(rawConv)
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
		tested := true
		return RemoteNotifyResponse{OK: true, Tested: &tested}, nil
	}
	if s.deps.DB != nil {
		existing, hasExisting, _ := store.GetMeta(s.deps.DB.Q, store.KeyRemoteNotifyConfig())
		enabled := true
		if hasExisting {
			enabled = existing.Enabled
		}
		if en, hasEn, err := boolField(data, "enabled"); err != nil {
			return nil, err
		} else if hasEn {
			enabled = en
		}
		channel := strField(data, "channel")
		if channel == "" && hasExisting {
			channel = existing.Channel
		}
		webhook := strField(data, "webhook")
		if webhook == "" {
			webhook = strField(data, "url")
		}
		if webhook == "" && hasExisting {
			webhook = existing.Webhook
		}
		cooldownSec := 0
		if hasExisting {
			cooldownSec = existing.CooldownSec
		}
		if rawCD, exists := data["cooldownSec"]; exists && rawCD != nil {
			n, err := parseStrictKeepaliveInt(rawCD, 0, 86400, "Invalid 'cooldownSec' value: expected integer between 0 and 86400")
			if err != nil {
				return nil, err
			}
			cooldownSec = n
		}
		cfg := store.RemoteNotifyConfig{
			Enabled:     enabled,
			Channel:     channel,
			Webhook:     webhook,
			CooldownSec: cooldownSec,
			UpdatedTs:   time.Now().UnixMilli(),
		}
		_ = store.SetMeta(s.deps.DB.Q, store.KeyRemoteNotifyConfig(), cfg)
	}
	return RemoteNotifyResponse{OK: true}, nil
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
	return StarPromptResponse{OK: true, State: state}, nil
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
	var pinPtr, hostOnlyPtr, showQuotaPtr, autoLaunchPtr *bool
	if v, ok, err := boolField(data, "alwaysOnTop"); err != nil {
		return nil, err
	} else if ok {
		pinPtr = &v
	}
	if v, ok, err := boolField(data, "hostOnly"); err != nil {
		return nil, err
	} else if ok {
		hostOnlyPtr = &v
	}
	if v, ok, err := boolField(data, "showQuota"); err != nil {
		return nil, err
	} else if ok {
		showQuotaPtr = &v
	}
	if v, ok, err := boolField(data, "autoLaunch"); err != nil {
		return nil, err
	} else if ok {
		autoLaunchPtr = &v
	}
	res := s.deps.Popout.Handle(ctx, PopoutRequest{
		Action:      PopoutAction(strField(data, "action")),
		Enabled:     enabledPtr,
		FocusOnly:   hostOnlyPtr,
		AlwaysOnTop: pinPtr,
		Theme:       strField(data, "theme"),
		Palette:     strField(data, "palette"),
		Lang:        strField(data, "lang"),
		ShowQuota:   showQuotaPtr,
		AutoLaunch:  autoLaunchPtr,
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
	return ToggleEnabledResponse{OK: true, Enabled: enabled}, nil
}

func (s *Service) handleUpdate(ctx context.Context, _ *http.Request, data map[string]any) (any, error) {
	if err := validateStringFields(data, "source", "version"); err != nil {
		return nil, err
	}
	if s.deps.Update == nil {
		return UpdateUnavailableResponse{OK: false, Error: "updater unavailable"}, nil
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
	return UpdateAppliedResponse{OK: true, Updated: true, Version: rel.Version}, nil
}
