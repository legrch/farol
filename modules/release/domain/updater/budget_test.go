package updater

import (
	"testing"
	"time"
)

func TestEntryBudgetCoversEveryDesktopWaitPlusExecution(t *testing.T) {
	// The desktop's readiness ceiling (300 s) and the longest admitted
	// waitSeconds (120 s) both fit, with 180 s left for execution.
	if EntryBudget != 600*time.Second || EntryBudget-300*time.Second-120*time.Second != 180*time.Second {
		t.Fatalf("budget %v", EntryBudget)
	}
}

func TestWaitUntilNeverExtendsTheOriginalBound(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		until time.Time
		wait  int
		want  time.Time
	}{
		{now.Add(time.Minute), 30, now.Add(30 * time.Second)},
		{now.Add(time.Minute), 120, now.Add(time.Minute)},
		{now.Add(time.Minute), 60, now.Add(time.Minute)},
		{now.Add(time.Minute), 0, now},
		{now.Add(-time.Second), 30, now.Add(-time.Second)},
	} {
		if got := WaitUntil(c.until, now, c.wait); !got.Equal(c.want) {
			t.Fatalf("WaitUntil(%v, %d) = %v, want %v", c.until, c.wait, got, c.want)
		}
	}
}
