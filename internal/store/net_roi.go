package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"agy-dart/internal/identity"
)

const (
	DefaultStandingTaxTokens      = 1134
	DefaultLazyStandingTaxTokens  = 421
	DefaultEagerStandingTaxTokens = 1795
)

type NetROIOptions struct {
	StandingTaxPerSession int64
	CurrentToolLoading    string
}

type NetROIReport struct {
	SessionID                       identity.SessionID `json:"sessionId"`
	CurrentToolLoading              string             `json:"currentToolLoading,omitempty"`
	TrackedSessions                 int64              `json:"trackedSessions"`
	ActiveSessions                  int64              `json:"activeSessions"`
	ZeroTriggerSessions             int64              `json:"zeroTriggerSessions"`
	ZeroTriggerPct                  float64            `json:"zeroTriggerPct"`
	BreakEvenSessions               int64              `json:"breakEvenSessions"`
	StandingTaxTokensPerSession     int64              `json:"standingTaxTokensPerSession"`
	LazyStandingTaxTokensPerSession int64              `json:"lazyStandingTaxTokensPerSession"`
	TotalStandingTaxTokens          int64              `json:"totalStandingTaxTokens"`
	HonestTokensSaved               int64              `json:"honestTokensSaved"`
	NetTokensSingleTurn             int64              `json:"netTokensSingleTurn"`
	RecommendedToolLoading          string             `json:"recommendedToolLoading"`
	Recommendation                  string             `json:"recommendation"`
}

func normalizeToolLoadingMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "lazy", "on-demand", "ondemand":
		return "lazy"
	case "eager", "all-eager", "alleager", "all":
		return "eager"
	default:
		return "fast-eager"
	}
}

func defaultStandingTaxForMode(mode string) int64 {
	switch mode {
	case "lazy":
		return DefaultLazyStandingTaxTokens
	case "eager":
		return DefaultEagerStandingTaxTokens
	default:
		return DefaultStandingTaxTokens
	}
}

func parseMetaTimestampMs(raw string) (int64, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return 0, false
	}
	var doc struct {
		Ts              *float64 `json:"ts"`
		UpdatedTs       *float64 `json:"updatedTs"`
		UpdatedAt       *float64 `json:"updated_ts"`
		LastHeartbeatTs *float64 `json:"lastHeartbeatTs"`
	}
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return 0, false
	}
	var best int64
	for _, p := range []*float64{doc.Ts, doc.UpdatedTs, doc.UpdatedAt, doc.LastHeartbeatTs} {
		if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) || *p < 1 || *p >= 9e18 {
			continue
		}
		if v := int64(*p); v > best {
			best = v
		}
	}
	if best <= 0 {
		return 0, false
	}
	return best, true
}

func sinceFloorISO(sinceTs int64) string {
	// Pad by 24h so negative RFC3339 offsets (down to -23:59) are never filtered out before parsing.
	return time.UnixMilli(sinceTs).UTC().Add(-24 * time.Hour).Format("2006-01-02T15:04:05")
}

func cutoffCeilISO(cutoffMs int64) string {
	// Pad by 24h so positive RFC3339 offsets (up to +23:59) are always included for parsed comparison.
	return time.UnixMilli(cutoffMs).UTC().Add(24 * time.Hour).Format("2006-01-02T15:04:05")
}

func parseCreatedAt(createdAt string) (time.Time, bool) {
	s := strings.TrimSpace(createdAt)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, err = time.Parse(time.RFC3339, s)
		if err != nil {
			return time.Time{}, false
		}
	}
	return t, true
}

func createdAtOnOrAfter(createdAt string, sinceTs int64) bool {
	t, ok := parseCreatedAt(createdAt)
	if !ok {
		return false
	}
	return !t.Before(time.UnixMilli(sinceTs))
}

func createdAtBefore(createdAt string, cutoffMs int64) bool {
	t, ok := parseCreatedAt(createdAt)
	if !ok {
		return false
	}
	return t.Before(time.UnixMilli(cutoffMs))
}

func DefaultNetROIReport(sess identity.SessionID, opts NetROIOptions) NetROIReport {
	currentMode := normalizeToolLoadingMode(opts.CurrentToolLoading)
	standingTax := opts.StandingTaxPerSession
	if standingTax <= 0 {
		standingTax = defaultStandingTaxForMode(currentMode)
	}
	lazyTax := int64(DefaultLazyStandingTaxTokens)
	if standingTax < lazyTax {
		lazyTax = standingTax
	}
	return NetROIReport{
		SessionID:                       identity.SessionID(normSessionID(sess)),
		CurrentToolLoading:              currentMode,
		StandingTaxTokensPerSession:     standingTax,
		LazyStandingTaxTokensPerSession: lazyTax,
		RecommendedToolLoading:          currentMode,
	}
}

func (q Q) NetROI(sess identity.SessionID, sinceTs int64, standingTaxPerSession int64) (NetROIReport, error) {
	return q.NetROIWithOptions(sess, sinceTs, NetROIOptions{
		StandingTaxPerSession: standingTaxPerSession,
		CurrentToolLoading:    "fast-eager",
	})
}

// Follow outputLedger's comparable streams and delivered replies. NetROI also
// credits guarded reads up to the host cutoff. Keep signed costs until summed.
var netSavedBytesSQL = fmt.Sprintf(`CASE
	WHEN output_bytes IS NULL OR key = 'dedup_bypass' THEN 0
	WHEN kind IN ('execution', 'batch', 'cli_filter', 'fast_search', 'fast_check')
		THEN sandbox_bytes - output_bytes
	WHEN kind IN ('index', 'retrieval', 'fast_slice', 'fast_read', 'fast_edit')
		THEN -output_bytes
	WHEN tool IN ('read_file', 'view_file') AND kind IN ('interception', 'dedup')
		THEN MAX(0, MIN(%d, MAX(sandbox_bytes, bytes)) - output_bytes)
	ELSE 0 END`, DefaultCutoffBytes)

func (q Q) NetROIWithOptions(sess identity.SessionID, sinceTs int64, opts NetROIOptions) (NetROIReport, error) {
	sid := normSessionID(sess)
	isAll := sid == "all" || sid == "lifetime"
	isApp := sid == "app" && sinceTs > 0
	currentMode := normalizeToolLoadingMode(opts.CurrentToolLoading)
	standingTaxPerSession := opts.StandingTaxPerSession
	if standingTaxPerSession <= 0 {
		standingTaxPerSession = defaultStandingTaxForMode(currentMode)
	}
	lazyTax := int64(DefaultLazyStandingTaxTokens)
	if standingTaxPerSession < lazyTax {
		lazyTax = standingTaxPerSession
	}

	var trackedSessions, activeSessions, breakEvenSessions, totalHonestSavedBytes int64
	// A later cost can offset the savings but cannot undo an earlier trigger.
	type savings struct{ net, peak int64 }
	addSavings := func(s savings) {
		if s.peak > 0 {
			activeSessions++
		}
		totalHonestSavedBytes += s.net
		if int64(math.Round(float64(s.net)/4.0)) >= standingTaxPerSession {
			breakEvenSessions++
		}
	}

	// Derive both counts from one event scan, even during concurrent writes.
	// Index order lets SQLite stream the per-event calculation to SUM and MAX.
	if !isAll && !isApp {
		var s savings
		err := q.qe.QueryRow(`
			SELECT COUNT(*) > 0 OR EXISTS (SELECT 1 FROM meta WHERE key IN (?, ?, ?)),
			       COALESCE(SUM(saved), 0), COALESCE(MAX(saved), 0)
			FROM (SELECT `+netSavedBytesSQL+` AS saved FROM events WHERE `+statsOwnerFilter+`)`,
			"conv_turn_seq:"+sid, "watchdog_lease:"+sid, "session_workspace:"+sid, sid, sid,
		).Scan(&trackedSessions, &s.net, &s.peak)
		if err != nil {
			return NetROIReport{}, err
		}
		addSavings(s)
	} else {
		tracked := make(map[string]struct{})
		track := func(id string) {
			id = strings.TrimSpace(id)
			if id != "" && id != "default" {
				tracked[id] = struct{}{}
			}
		}

		var rows *sql.Rows
		var err error
		var bySession map[string]savings
		const eligible = "TRIM(session_id) NOT IN ('', 'default')"
		if isApp {
			bySession = make(map[string]savings)
			rows, err = q.qe.Query("SELECT TRIM(COALESCE(claimed_conv, session_id)), "+netSavedBytesSQL+", 0, created_at FROM events WHERE created_at >= ? AND "+eligible, sinceFloorISO(sinceTs))
		} else {
			rows, err = q.qe.Query(`
				SELECT id, SUM(saved), MAX(saved), '' FROM (
					SELECT TRIM(COALESCE(claimed_conv, session_id)) AS id, ` + netSavedBytesSQL + ` AS saved
					FROM events WHERE ` + eligible + `
				) GROUP BY id`)
		}
		if err != nil {
			return NetROIReport{}, err
		}
		var id, createdAt string
		var s savings
		for rows.Next() {
			if err := rows.Scan(&id, &s.net, &s.peak, &createdAt); err != nil {
				_ = rows.Close()
				return NetROIReport{}, err
			}
			if isApp && !createdAtOnOrAfter(createdAt, sinceTs) {
				continue
			}
			if isApp {
				total := bySession[id]
				total.net += s.net
				total.peak = max(total.peak, s.net)
				bySession[id] = total
			} else {
				track(id)
				addSavings(s)
			}
		}
		if err := rows.Err(); err != nil {
			return NetROIReport{}, err
		}
		for id, saved := range bySession {
			track(id)
			addSavings(saved)
		}

		// Lifetime queries only need keys and can use the covering index.
		metaValue := "''"
		if isApp {
			metaValue = "value"
		}
		for _, prefix := range []string{"conv_turn_seq:", "watchdog_lease:", "session_workspace:"} {
			upper := prefix[:len(prefix)-1] + ";"
			rows, err := q.qe.Query("SELECT key, "+metaValue+" FROM meta WHERE key >= ? AND key < ?", prefix, upper)
			if err != nil {
				return NetROIReport{}, err
			}
			for rows.Next() {
				var k, v string
				if err := rows.Scan(&k, &v); err != nil {
					_ = rows.Close()
					return NetROIReport{}, err
				}
				if isApp {
					ts, ok := parseMetaTimestampMs(v)
					if !ok || ts < sinceTs {
						continue
					}
				}
				track(strings.TrimPrefix(k, prefix))
			}
			if err := rows.Err(); err != nil {
				return NetROIReport{}, err
			}
		}
		trackedSessions = int64(len(tracked))
	}

	zeroTriggerSessions := trackedSessions - activeSessions
	if zeroTriggerSessions < 0 {
		zeroTriggerSessions = 0
	}
	var zeroTriggerPct float64
	if trackedSessions > 0 {
		zeroTriggerPct = math.Round((float64(zeroTriggerSessions)/float64(trackedSessions))*1000) / 10
	}
	totalStandingTaxTokens := trackedSessions * standingTaxPerSession
	honestTokensSaved := int64(math.Round(float64(max(0, totalHonestSavedBytes)) / 4.0))
	netTokensSingleTurn := honestTokensSaved - totalStandingTaxTokens

	recToolLoading := currentMode
	recommendation := ""
	if trackedSessions > 0 {
		switch {
		case currentMode == "lazy":
			recToolLoading = "lazy"
			recommendation = fmt.Sprintf(
				"Already running lazy tool-loading (%d tok/window; %.1f%% zero-trigger, net single-turn: %+d tokens).",
				standingTaxPerSession, zeroTriggerPct, netTokensSingleTurn,
			)
		case trackedSessions >= 5 && (zeroTriggerPct >= 50.0 || netTokensSingleTurn < 0):
			recToolLoading = "lazy"
			savePerWindow := standingTaxPerSession - lazyTax
			recommendation = fmt.Sprintf(
				"%.1f%% of tracked sessions had zero triggers (net single-turn: %d tokens); run agy-dart tool-loading lazy to save ~%d tokens/window (%d -> %d).",
				zeroTriggerPct, netTokensSingleTurn, savePerWindow, standingTaxPerSession, lazyTax,
			)
		default:
			if currentMode == "fast-eager" {
				recommendation = fmt.Sprintf(
					"Active trigger rate (%.1f%% zero-trigger, net single-turn: %+d tokens) supports default fast-eager loading.",
					zeroTriggerPct, netTokensSingleTurn,
				)
			} else {
				recommendation = fmt.Sprintf(
					"Active trigger rate (%.1f%% zero-trigger, net single-turn: %+d tokens) supports %s loading.",
					zeroTriggerPct, netTokensSingleTurn, currentMode,
				)
			}
		}
	}

	return NetROIReport{
		SessionID:                       identity.SessionID(sid),
		CurrentToolLoading:              currentMode,
		TrackedSessions:                 trackedSessions,
		ActiveSessions:                  activeSessions,
		ZeroTriggerSessions:             zeroTriggerSessions,
		ZeroTriggerPct:                  zeroTriggerPct,
		BreakEvenSessions:               breakEvenSessions,
		StandingTaxTokensPerSession:     standingTaxPerSession,
		LazyStandingTaxTokensPerSession: lazyTax,
		TotalStandingTaxTokens:          totalStandingTaxTokens,
		HonestTokensSaved:               honestTokensSaved,
		NetTokensSingleTurn:             netTokensSingleTurn,
		RecommendedToolLoading:          recToolLoading,
		Recommendation:                  recommendation,
	}, nil
}
