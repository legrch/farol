//go:build darwin || linux

package audit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/audit"
)

func TestOldAndOverBudgetSegmentsGoWithTheirIndexes(t *testing.T) {
	directory := private(t)
	day := audit.Day.Milliseconds()
	now := start
	limits := audit.Kept
	limits.Entries = 2
	r := New(directory, limits, clockAt(now))
	for n, at := range []int64{now - 31*day, now - 3*day, now - 2*day, now - day} {
		if err := r.Append([]audit.Entry{entryAt(n, at)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.SaveCounters("1000000000000-00000000-0000-4000-8000-000000000000", audit.Counters{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Prune(); err != nil {
		t.Fatal(err)
	}
	indexes, _ := filepath.Glob(filepath.Join(directory, "*.index.json"))
	stale, _ := filepath.Glob(filepath.Join(directory, "*.diagnostics.json"))
	if len(segments(t, directory)) != 2 || len(indexes) != 2 || len(stale) != 0 {
		t.Fatal(segments(t, directory), indexes, stale)
	}
	// The segment being written may go; the next record begins another.
	limits.Entries = 0
	r.limits = limits
	if err := r.Prune(); err != nil || r.segment != "" {
		t.Fatal(err, r.segment)
	}
}

func TestAMissingDamagedOrStaleIndexIsWrittenAgain(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.Append([]audit.Entry{entryAt(1, start-audit.Day.Milliseconds()), entryAt(2, start)}); err != nil {
		t.Fatal(err)
	}
	if err := r.Prune(); err != nil {
		t.Fatal(err)
	}
	index := segments(t, directory)[0] + ".index.json"
	want, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	for _, damage := range []string{"", "not json", `{"minAt":1,"maxAt":2,"count":9}`} {
		if damage == "" {
			err = os.Remove(index)
		} else {
			err = os.WriteFile(index, []byte(damage), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		// A new owner holds no earlier read of this segment.
		if err := New(directory, audit.Kept, clockAt(start)).Prune(); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(index); err != nil || string(got) != string(want) {
			t.Fatalf("%q left %s %v", damage, got, err)
		}
	}
}

// The existing rule, kept: an oversized segment counts as a full log of unknown
// age, so it sorts newest and every readable segment goes while it stays. Only
// its byte size can remove it. A known defect, not changed by the move.
func TestASegmentTooLargeToReadCountsAsAFullLog(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.Append([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	huge := make([]byte, audit.Kept.SegmentBytes+audit.Slack+1)
	if err := os.WriteFile(filepath.Join(directory, "1790000000000-00000000-0000-4000-8000-000000000009.jsonl"), huge, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Prune(); err != nil || len(segments(t, directory)) != 1 {
		t.Fatal(err, segments(t, directory))
	}
}
