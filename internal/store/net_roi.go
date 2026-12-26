package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"agy-dart/internal/identity"
)

const (
	DefaultStandingTaxTokens      = 1127
	DefaultLazyStandingTaxTokens  = 421
	DefaultEagerStandingTaxTokens = 1788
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

	var sinceFloor string
	if isApp {
		sinceFloor = sinceFloorISO(sinceTs)
	}

	metaPrefixes := []string{"conv_turn_seq:", "watchdog_lease:", "session_workspace:"}
	var trackedSessions int64
	switch {
	case isAll:
		tracked := make(map[string]struct{})
		evRows, err := q.qe.Query("SELECT DISTINCT session_id FROM events")
		if err != nil {
			return NetROIReport{}, err
		}
		for evRows.Next() {
			var id string
			if sErr := evRows.Scan(&id); sErr != nil {
				_ = evRows.Close()
				return NetROIReport{}, sErr
			}
			id = strings.TrimSpace(id)
			if id != "" && id != "default" {
				tracked[id] = struct{}{}
			}
		}
		if rErr := evRows.Err(); rErr != nil {
			_ = evRows.Close()
			return NetROIReport{}, rErr
		}
		_ = evRows.Close()

		for _, prefix := range metaPrefixes {
			upper := prefix[:len(prefix)-1] + ";"
			mRows, err := q.qe.Query("SELECT key FROM meta WHERE key >= ? AND key < ?", prefix, upper)
			if err != nil {
				return NetROIReport{}, err
			}
			for mRows.Next() {
				var k string
				if sErr := mRows.Scan(&k); sErr != nil {
					_ = mRows.Close()
					return NetROIReport{}, sErr
				}
				id := strings.TrimSpace(strings.TrimPrefix(k, prefix))
				if id != "" && id != "default" {
					tracked[id] = struct{}{}
				}
			}
			if rErr := mRows.Err(); rErr != nil {
				_ = mRows.Close()
				return NetROIReport{}, rErr
			}
			_ = mRows.Close()
		}
		trackedSessions = int64(len(tracked))

	case isApp:
		evRows, err := q.qe.Query("SELECT session_id, created_at FROM events WHERE created_at >= ?", sinceFloor)
		if err != nil {
			return NetROIReport{}, err
		}
		tracked := make(map[string]struct{})
		for evRows.Next() {
			var id, createdAt string
			if sErr := evRows.Scan(&id, &createdAt); sErr != nil {
				_ = evRows.Close()
				return NetROIReport{}, sErr
			}
			if !createdAtOnOrAfter(createdAt, sinceTs) {
				continue
			}
			id = strings.TrimSpace(id)
			if id != "" && id != "default" {
				tracked[id] = struct{}{}
			}
		}
		if rErr := evRows.Err(); rErr != nil {
			_ = evRows.Close()
			return NetROIReport{}, rErr
		}
		_ = evRows.Close()

		for _, prefix := range metaPrefixes {
			upper := prefix[:len(prefix)-1] + ";"
			mRows, err := q.qe.Query("SELECT key, value FROM meta WHERE key >= ? AND key < ?", prefix, upper)
			if err != nil {
				return NetROIReport{}, err
			}
			for mRows.Next() {
				var k, v string
				if sErr := mRows.Scan(&k, &v); sErr != nil {
					_ = mRows.Close()
					return NetROIReport{}, sErr
				}
				ts, ok := parseMetaTimestampMs(v)
				if !ok || ts < sinceTs {
					continue
				}
				id := strings.TrimSpace(strings.TrimPrefix(k, prefix))
				if id != "" && id != "default" {
					tracked[id] = struct{}{}
				}
			}
			if rErr := mRows.Err(); rErr != nil {
				_ = mRows.Close()
				return NetROIReport{}, rErr
			}
			_ = mRows.Close()
		}
		trackedSessions = int64(len(tracked))

	default:
		var exists int
		err := q.qe.QueryRow(
			`SELECT 1 WHERE EXISTS (SELECT 1 FROM events WHERE session_id = ?)
			 OR EXISTS (SELECT 1 FROM meta WHERE key IN (?, ?, ?))`,
			sid, "conv_turn_seq:"+sid, "watchdog_lease:"+sid, "session_workspace:"+sid,
		).Scan(&exists)
		if err == nil && exists == 1 {
			trackedSessions = 1
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return NetROIReport{}, err
		}
	}

	var activeSessions, breakEvenSessions, totalHonestSavedBytes int64
	if isApp {
		aRows, aErr := q.qe.Query(
			fmt.Sprintf("SELECT TRIM(session_id), %s, created_at FROM events WHERE COALESCE(key, '') != 'dedup_bypass' AND created_at >= ? AND TRIM(session_id) != '' AND TRIM(session_id) != 'default'", effectiveSavedBytesSQL),
			sinceFloor,
		)
		if aErr != nil {
			return NetROIReport{}, aErr
		}
		defer aRows.Close()
		perSession := make(map[string]int64)
		for aRows.Next() {
			var rowSID, createdAt string
			var savedBytes int64
			if sErr := aRows.Scan(&rowSID, &savedBytes, &createdAt); sErr != nil {
				return NetROIReport{}, sErr
			}
			if !createdAtOnOrAfter(createdAt, sinceTs) {
				continue
			}
			perSession[rowSID] += savedBytes
		}
		if rErr := aRows.Err(); rErr != nil {
			return NetROIReport{}, rErr
		}
		for _, savedBytes := range perSession {
			if savedBytes > 0 {
				activeSessions++
			}
			totalHonestSavedBytes += savedBytes
			if int64(math.Round(float64(savedBytes)/4.0)) >= standingTaxPerSession {
				breakEvenSessions++
			}
		}
	} else {
		var rows *sql.Rows
		var err error
		savedBase := fmt.Sprintf(
			"SELECT session_id, COALESCE(SUM(%s), 0) FROM events WHERE COALESCE(key, '') != 'dedup_bypass'",
			effectiveSavedBytesSQL,
		)
		if isAll {
			rows, err = q.qe.Query(savedBase + " AND TRIM(session_id) != '' AND TRIM(session_id) != 'default' GROUP BY TRIM(session_id)")
		} else {
			rows, err = q.qe.Query(savedBase+" AND session_id = ? GROUP BY session_id", sid)
		}
		if err != nil {
			return NetROIReport{}, err
		}
		defer rows.Close()

		for rows.Next() {
			var rowSID string
			var savedBytes int64
			if sErr := rows.Scan(&rowSID, &savedBytes); sErr != nil {
				return NetROIReport{}, sErr
			}
			if savedBytes > 0 {
				activeSessions++
			}
			totalHonestSavedBytes += savedBytes
			if int64(math.Round(float64(savedBytes)/4.0)) >= standingTaxPerSession {
				breakEvenSessions++
			}
		}
		if rErr := rows.Err(); rErr != nil {
			return NetROIReport{}, rErr
		}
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
	honestTokensSaved := int64(math.Round(float64(totalHonestSavedBytes) / 4.0))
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
