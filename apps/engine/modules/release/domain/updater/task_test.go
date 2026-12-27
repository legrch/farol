package updater

import (
	"math"
	"testing"
)

func TestTaskGrantExpired(t *testing.T) {
	expiry := int64(1000)
	for _, tc := range []struct {
		name  string
		grant TaskGrant
		want  bool
	}{
		{"no route", TaskGrant{NowMS: taskGrantLifetimeMS}, false},
		{"before boundary", TaskGrant{NowMS: expiry + taskGrantLifetimeMS - 1, ExpiresMS: &expiry}, false},
		{"at boundary", TaskGrant{NowMS: expiry + taskGrantLifetimeMS, ExpiresMS: &expiry}, true},
		{"future route", TaskGrant{NowMS: 0, ExpiresMS: &expiry}, false},
		{"large time", TaskGrant{NowMS: math.MaxInt64, ExpiresMS: &expiry}, true},
		{"invalid now", TaskGrant{NowMS: -1, ExpiresMS: &expiry}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.grant.Expired(); got != tc.want {
				t.Fatalf("Expired() = %v, want %v", got, tc.want)
			}
		})
	}
	negative := int64(-1)
	if (TaskGrant{NowMS: math.MaxInt64, ExpiresMS: &negative}).Expired() {
		t.Fatal("negative expiry accepted")
	}
}

func TestTaskGrantClear(t *testing.T) {
	now := taskGrantLifetimeMS + 1000
	live, ended, longEnded, invalid := now+1, now-1, int64(1000), int64(-1)
	cutoff := int64(1000 * 1_000_000)
	for _, tc := range []struct {
		name   string
		grant  TaskGrant
		count  int
		newest int64
		want   bool
	}{
		{"no tasks", TaskGrant{NowMS: now, ExpiresMS: &live}, 0, 0, true},
		{"live grant holds old", TaskGrant{NowMS: now, ExpiresMS: &live}, 1, 0, false},
		{"no route exact boundary", TaskGrant{NowMS: now}, 1, cutoff, true},
		{"no route one nanosecond short", TaskGrant{NowMS: now}, 1, cutoff + 1, false},
		{"ended route old task", TaskGrant{NowMS: now, ExpiresMS: &ended}, 1, cutoff, true},
		{"ended route young task", TaskGrant{NowMS: now, ExpiresMS: &ended}, 1, cutoff + 1, false},
		{"future task", TaskGrant{NowMS: now}, 1, now*1_000_000 + 1, false},
		{"long expired route", TaskGrant{NowMS: now, ExpiresMS: &longEnded}, 1, math.MaxInt64, true},
		{"before twelve hours", TaskGrant{NowMS: taskGrantLifetimeMS - 1}, 1, 0, false},
		{"large now no overflow", TaskGrant{NowMS: math.MaxInt64}, 1, math.MaxInt64, true},
		{"negative count", TaskGrant{NowMS: now}, -1, 0, false},
		{"old negative timestamp", TaskGrant{NowMS: now}, 1, -1, true},
		{"negative with live route", TaskGrant{NowMS: now, ExpiresMS: &live}, 1, -1, false},
		{"negative too young", TaskGrant{NowMS: 0}, 1, -1, false},
		{"negative just before threshold", TaskGrant{NowMS: taskGrantLifetimeMS - 1}, 1, -1_000_001, true},
		{"negative just after threshold", TaskGrant{NowMS: taskGrantLifetimeMS - 1}, 1, -999_999, false},
		{"negative now", TaskGrant{NowMS: -1}, 0, 0, false},
		{"negative expiry", TaskGrant{NowMS: now, ExpiresMS: &invalid}, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.grant.Clear(tc.count, tc.newest); got != tc.want {
				t.Fatalf("Clear() = %v, want %v", got, tc.want)
			}
		})
	}
}
