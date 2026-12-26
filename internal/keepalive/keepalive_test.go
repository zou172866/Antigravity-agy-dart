package keepalive

import (
	"testing"

	"agy-dart/internal/lease"
)

func boolPtr(v bool) *bool { return &v }
func intPtr(v int) *int    { return &v }

func TestResolve6BranchPrecedence(t *testing.T) {
	tests := []struct {
		name string
		src  Sources
		want Policy
	}{
		{
			name: "subagent always disabled",
			src:  Sources{IsSubagent: true, ConvEnabled: boolPtr(true), ConvMax: intPtr(3)},
			want: Policy{Enabled: false, MaxCount: 0, Explicit: false},
		},
		{
			name: "env disabled overrides everything",
			src:  Sources{EnvEnabled: boolPtr(false), ConvEnabled: boolPtr(true), ConvMax: intPtr(3)},
			want: Policy{Enabled: false, MaxCount: 0, Explicit: false},
		},
		{
			name: "branch 1: convEnabled=false overrides envMaxCount=2",
			src:  Sources{ConvEnabled: boolPtr(false), EnvMaxCount: intPtr(2)},
			want: Policy{Enabled: false, MaxCount: 2, Explicit: false},
		},
		{
			name: "branch 1: convEnabled=true",
			src:  Sources{ConvEnabled: boolPtr(true)},
			want: Policy{Enabled: true, MaxCount: 1, Explicit: true},
		},
		{
			name: "branch 2: convMax >= 1 enables keepalive",
			src:  Sources{ConvMax: intPtr(3)},
			want: Policy{Enabled: true, MaxCount: 3, Explicit: true},
		},
		{
			name: "branch 2: convMax=0 disables even if globalMax=2",
			src:  Sources{ConvMax: intPtr(0), GlobalMax: 2, GlobalMaxExplicit: true},
			want: Policy{Enabled: false, MaxCount: 0, Explicit: false},
		},
		{
			name: "branch 2: convMax=0 disables even if config explicit enabled",
			src:  Sources{ConvMax: intPtr(0), ConfigEnabled: true, ConfigMaxCount: 2, ConfigExplicit: true},
			want: Policy{Enabled: false, MaxCount: 0, Explicit: false},
		},
		{
			name: "branch 3: envMaxCount >= 1",
			src:  Sources{EnvMaxCount: intPtr(2)},
			want: Policy{Enabled: true, MaxCount: 2, Explicit: true},
		},
		{
			name: "branch 3: envMaxCount=0 disables even if globalMax=2",
			src:  Sources{EnvMaxCount: intPtr(0), GlobalMax: 2, GlobalMaxExplicit: true},
			want: Policy{Enabled: false, MaxCount: 0, Explicit: false},
		},
		{
			name: "branch 4: envEnabled=true",
			src:  Sources{EnvEnabled: boolPtr(true)},
			want: Policy{Enabled: true, MaxCount: 1, Explicit: true},
		},
		{
			name: "branch 5: globalMaxExplicit >= 1",
			src:  Sources{GlobalMax: 4, GlobalMaxExplicit: true},
			want: Policy{Enabled: true, MaxCount: 4, Explicit: true},
		},
		{
			name: "branch 6: configExplicit enabled with default max",
			src:  Sources{ConfigExplicit: true, ConfigEnabled: true, ConfigMaxCount: 2},
			want: Policy{Enabled: true, MaxCount: 2, Explicit: true},
		},
		{
			name: "default unconfigured is disabled",
			src:  Sources{ConfigEnabled: true, ConfigMaxCount: 1, ConfigExplicit: false},
			want: Policy{Enabled: false, MaxCount: 1, Explicit: false},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Resolve(tc.src)
			if got != tc.want {
				t.Errorf("Resolve() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDecide(t *testing.T) {
	baseLease := lease.Lease{
		ConversationID: "conv-1",
		Phase:          lease.Idle,
		Subphase:       "stopped",
		IdleAnchorTs:   100_000,
		CacheOriginTs:  100_000,
		ContextTokens:  50_000,
		StopReason:     "end_turn",
	}
	basePolicy := Policy{Enabled: true, MaxCount: 2, Explicit: true}

	t.Run("fires in auto lead window", func(t *testing.T) {
		d := Decide(State{}, Inputs{
			Lease:           baseLease,
			Policy:          basePolicy,
			EffectiveTTLSec: 300,
			LeadSec:         60,
		}, 100_000+250_000)
		if d.Kind != Fire || d.Reason != "fire" {
			t.Fatalf("expected Fire, got %+v", d)
		}
	})

	t.Run("not_due before lead window", func(t *testing.T) {
		d := Decide(State{}, Inputs{
			Lease:           baseLease,
			Policy:          basePolicy,
			EffectiveTTLSec: 300,
			LeadSec:         60,
		}, 100_000+200_000)
		if d.Kind != Skip || d.Reason != "not_due" {
			t.Fatalf("expected Skip(not_due), got %+v", d)
		}
	})

	t.Run("single-flight per idleAnchorTs", func(t *testing.T) {
		d := Decide(State{LastIdleAnchorTs: 100_000}, Inputs{
			Lease:           baseLease,
			Policy:          basePolicy,
			EffectiveTTLSec: 300,
			LeadSec:         60,
		}, 100_000+250_000)
		if d.Kind != Skip || d.Reason != "single_flight" {
			t.Fatalf("expected Skip(single_flight), got %+v", d)
		}
	})

	t.Run("sleep_jump suppresses keepalive", func(t *testing.T) {
		d := Decide(State{}, Inputs{
			Lease:           baseLease,
			Policy:          basePolicy,
			SleepJump:       true,
			EffectiveTTLSec: 300,
		}, 100_000+250_000)
		if d.Kind != Skip || d.Reason != "sleep_jump" {
			t.Fatalf("expected Skip(sleep_jump), got %+v", d)
		}
	})

	t.Run("cold_miss_tripped trips breaker", func(t *testing.T) {
		d := Decide(State{ColdMissTripped: true}, Inputs{
			Lease:           baseLease,
			Policy:          basePolicy,
			EffectiveTTLSec: 300,
		}, 100_000+250_000)
		if d.Kind != TripColdMiss || d.Reason != "cold_miss_tripped" {
			t.Fatalf("expected TripColdMiss, got %+v", d)
		}
	})

	t.Run("short_cliff_churn pauses without consuming quota", func(t *testing.T) {
		d := Decide(State{}, Inputs{
			Lease:             baseLease,
			Policy:            basePolicy,
			ShortCliffBlocked: true,
			EffectiveTTLSec:   300,
		}, 100_000+250_000)
		if d.Kind != PauseShortCliff || d.Reason != "short_cliff_churn" {
			t.Fatalf("expected PauseShortCliff, got %+v", d)
		}
	})

	t.Run("auto 25s vs manual 15s cooldown", func(t *testing.T) {
		now := int64(100_000 + 250_000)
		st := State{LastSentTs: now - 20_000, LastIdleAnchorTs: 50_000}

		dAuto := Decide(st, Inputs{
			Lease:           baseLease,
			Policy:          basePolicy,
			EffectiveTTLSec: 300,
		}, now)
		if dAuto.Kind != Skip || dAuto.Reason != "cooldown" {
			t.Fatalf("expected auto cooldown at 20s, got %+v", dAuto)
		}

		dMan := Decide(st, Inputs{
			Lease:           baseLease,
			Policy:          basePolicy,
			Manual:          true,
			EffectiveTTLSec: 300,
		}, now)
		if dMan.Kind != Fire {
			t.Fatalf("expected manual fire at 20s (>15s), got %+v", dMan)
		}
	})

	t.Run("narrow_margin skips when remSec <= effectiveMinRemainSec", func(t *testing.T) {
		d := Decide(State{}, Inputs{
			Lease:           baseLease,
			Policy:          basePolicy,
			EffectiveTTLSec: 300,
			LeadSec:         60,
			MinRemainSec:    20,
		}, 100_000+285_000)
		if d.Kind != NarrowMargin || d.Reason != "narrow_margin" {
			t.Fatalf("expected NarrowMargin, got %+v", d)
		}
	})

	t.Run("fixed-interval mode ignores narrow_margin and triggers at interval - delivery", func(t *testing.T) {
		d := Decide(State{}, Inputs{
			Lease:           baseLease,
			Policy:          basePolicy,
			EffectiveTTLSec: 300,
			IntervalSec:     120,
			DeliveryCompSec: 5,
		}, 100_000+116_000)
		if d.Kind != Fire {
			t.Fatalf("expected Fire in fixed-interval mode, got %+v", d)
		}
	})

	t.Run("exhausted and ineligible stop reason", func(t *testing.T) {
		dEx := Decide(State{UsedCount: 2}, Inputs{
			Lease:           baseLease,
			Policy:          basePolicy,
			EffectiveTTLSec: 300,
		}, 100_000+250_000)
		if dEx.Kind != Exhausted {
			t.Fatalf("expected Exhausted, got %+v", dEx)
		}

		canceled := baseLease
		canceled.StopReason = "EXECUTOR_TERMINATION_REASON_USER_CANCELED"
		dCan := Decide(State{}, Inputs{
			Lease:           canceled,
			Policy:          basePolicy,
			EffectiveTTLSec: 300,
		}, 100_000+250_000)
		if dCan.Kind != Skip || dCan.Reason != "ineligible_stop_reason" {
			t.Fatalf("expected ineligible_stop_reason, got %+v", dCan)
		}
	})
}
