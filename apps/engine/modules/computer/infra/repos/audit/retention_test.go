//go:build darwin || linux

package audit

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestOldAndOverBudgetSegmentsGoWithTheirIndexes(t *testing.T) {
	directory := private(t)
	day := audit.Day.Milliseconds()
	now := start
	limits := audit.Kept
	limits.Entries = 2
	r := New(directory, limits, clockAt(now))
	for n, at := range []int64{now - 31*day, now - 3*day, now - 2*day, now - day} {
		if err := r.AppendEntries([]audit.Entry{entryAt(n, at)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.SaveCounters(repoport.SaveCountersParams{
		Writer:   "1000000000000-00000000-0000-4000-8000-000000000000",
		Counters: audit.Counters{},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.PruneSegments(); err != nil {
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
	if err := r.PruneSegments(); err != nil || r.segment != "" {
		t.Fatal(err, r.segment)
	}
}

// grown is a segment too large to be read, named by its time.
func grown(t *testing.T, directory string, at int64) {
	t.Helper()
	name := strconv.FormatInt(at, 10) + "-00000000-0000-4000-8000-000000000009.jsonl"
	if err := os.WriteFile(filepath.Join(directory, name), make([]byte, audit.Kept.SegmentBytes+audit.Slack+1), 0o600); err != nil {
		t.Fatal(err)
	}
}

func kept(r *Repo) (ids []string, corrupt int64) {
	read := r.ReadEntries(repoport.ReadEntriesParams{Labels: nil})
	for _, entry := range read.Entries {
		ids = append(ids, entry.ID[len(entry.ID)-1:])
	}
	slices.Sort(ids)
	return ids, read.Corrupt
}

func TestSegmentIndexBytes(t *testing.T) {
	first, last := int64(11), int64(22)
	for _, row := range []struct {
		index audit.Index
		want  string
	}{
		{
			index: audit.Index{
				First: &first,
				Last:  &last,
				Count: 3,
			},
			want: `{"first":11,"last":22,"count":3}`,
		},
		{
			index: audit.Index{},
			want:  `{"first":null,"last":null,"count":0}`,
		},
	} {
		if got := indexBytes(row.index); string(got) != row.want {
			t.Fatalf("index %s, want %s", got, row.want)
		}
	}
}

func TestRetentionCountsTheIndexOnEveryPass(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.AppendEntries([]audit.Entry{entryAt(1, start)}); err != nil {
		t.Fatal(err)
	}
	if err := r.PruneSegments(); err != nil {
		t.Fatal(err)
	}
	name := segments(t, directory)[0]
	total := int64(0)
	for _, path := range []string{name, name + ".index.json"} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
	}
	r.limits.Bytes = total
	if err := r.PruneSegments(); err != nil || len(segments(t, directory)) != 1 {
		t.Fatal("exact fit", err)
	}
	r.limits.Bytes--
	if err := r.PruneSegments(); err != nil || len(segments(t, directory)) != 0 {
		t.Fatal("over budget", err)
	}
}
