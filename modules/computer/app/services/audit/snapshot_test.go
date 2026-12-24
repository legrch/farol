package audit

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/domain/audit"
)

// pageBytes is what the pipe's own encoder writes for a page's entries.
func pageBytes(entries [][]byte) int {
	list := make([]json.RawMessage, len(entries))
	for n, each := range entries {
		list[n] = each
	}
	encoded, err := json.Marshal(list)
	if err != nil {
		panic(err)
	}
	return len(encoded)
}

func TestASnapshotIsPagedUnderItsBoundAndAgreesWithItself(t *testing.T) {
	s, store, _ := composed(t)
	// Each of these characters is six bytes on the pipe.
	long := strings.Repeat("a&<> \u2028", 400)
	const total = 200
	for n := range total {
		appended(t, s, entry(t, n+1, map[string]any{"target": map[string]any{"relativePath": long}}))
	}
	// A path is kept only for a known workspace; make the entries large here.
	for n := range store.entries {
		store.entries[n].Target.RelativePath = &long
	}
	ctx := context.Background()
	first, err := s.Snapshot(ctx, SnapshotQuery{Writer: writer})
	if err != nil || first.Next == "" {
		t.Fatal(first, err)
	}
	pages, seen := 0, 0
	for result := first; ; pages++ {
		size := pageBytes(result.Entries) + len(result.Counters) + 1024
		if size > audit.PageBytes {
			t.Fatal("a page of", size)
		}
		seen += len(result.Entries)
		if result.Next == "" {
			break
		}
		// Later records do not move a page of an older read.
		appended(t, s, entry(t, 1000+pages, nil))
		if result, err = s.Snapshot(ctx, SnapshotQuery{Writer: writer, Cursor: result.Next}); err != nil {
			t.Fatal(err)
		}
	}
	if seen != total || pages < 2 {
		t.Fatal(seen, pages)
	}
	var oldest audit.Entry
	if json.Unmarshal(first.Entries[0], &oldest) != nil || oldest.At != start.UnixMilli()+1 {
		t.Fatal(oldest.At)
	}
}

func TestAnUnchangedLogIsNotSentAgain(t *testing.T) {
	s, store, _ := composed(t)
	ctx := context.Background()
	appended(t, s, entry(t, 1, nil))
	first, _ := s.Snapshot(ctx, SnapshotQuery{Writer: writer})
	same, _ := s.Snapshot(ctx, SnapshotQuery{Writer: writer, Known: first.Revision})
	if !same.Unchanged || len(same.Entries) != 0 || len(s.held) != 1 {
		t.Fatal(same)
	}
	store.corrupt = 1
	changed, _ := s.Snapshot(ctx, SnapshotQuery{Writer: writer, Known: first.Revision})
	if changed.Unchanged || changed.Corrupt != 1 || changed.Revision == first.Revision {
		t.Fatal(changed)
	}
}

func TestAPageNoLongerHeldIsRefused(t *testing.T) {
	s, _, _ := composed(t)
	ctx := context.Background()
	var revisions []string
	for n := range heldLimit + 1 {
		appended(t, s, entry(t, n+1, nil))
		got, _ := s.Snapshot(ctx, SnapshotQuery{})
		revisions = append(revisions, got.Revision)
	}
	for _, cursor := range []string{revisions[0] + ":1", revisions[4] + ":9", revisions[4] + ":x", "none:1"} {
		if _, err := s.Snapshot(ctx, SnapshotQuery{Cursor: cursor}); !errors.Is(err, ErrExpired) {
			t.Error(cursor, err)
		}
	}
	if got, err := s.Snapshot(ctx, SnapshotQuery{Cursor: revisions[4] + ":1"}); err != nil || len(got.Entries) != 4 {
		t.Fatal(got, err)
	}
}

func TestTheReadersAndTheOwnersFilesAreNotCountedTwice(t *testing.T) {
	s, store, _ := composed(t)
	store.counters = map[string]audit.Counters{writer: {WriteFailures: 5}, "other": {WriteFailures: 2}, "owner": {WriteFailures: 100}}
	s.own.WriteFailures = 1
	got, _ := s.Snapshot(context.Background(), SnapshotQuery{Writer: writer})
	if counters, ok := audit.ParseCounters(got.Counters); !ok || counters.WriteFailures != 3 {
		t.Fatalf("%s %v", got.Counters, store.excluded)
	}
}

// A reader that names the workspaces reads under its names, not the ones told,
// and without the counts it holds itself.
func TestRetainedReadsUnderTheGivenNames(t *testing.T) {
	s, store, _ := composed(t)
	appended(t, s, entry(t, 1, nil))
	store.counters = map[string]audit.Counters{writer: {WriteFailures: 5}, "other": {WriteFailures: 2}}
	store.corrupt, store.incomplete = 1, true
	s.own.DroppedEntries = 4
	pruned := store.pruned
	labels := []audit.Label{{WorkspaceID: "w", Label: "Docs"}}
	got, err := s.Retained(context.Background(), RetainedQuery{Writer: writer, Labels: labels})
	if err != nil {
		t.Fatal(err)
	}
	read := got.Read
	if !slices.Equal(store.named, labels) || len(read.Entries) != 1 || read.Counters.WriteFailures != 2 ||
		read.Counters.DroppedEntries != 4 || read.Corrupt != 1 || !read.Incomplete || store.pruned != pruned || len(s.held) != 0 {
		t.Fatal(store.named, read)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := s.Retained(ended, RetainedQuery{}); got != nil || err == nil {
		t.Fatal(got, err)
	}
}

// While the log is in the state of a held read it is answered from that read;
// anything the answer depends on ends that.
func TestALogInTheStateOfAReadIsNotReadAgain(t *testing.T) {
	s, store, now := composed(t)
	ctx := context.Background()
	store.state = "one"
	appended(t, s, entry(t, 1, nil))
	ask := func(by, known string) (*SnapshotResult, int) {
		t.Helper()
		before := store.reads
		result, err := s.Snapshot(ctx, SnapshotQuery{Writer: by, Known: known})
		if err != nil {
			t.Fatal(err)
		}
		return result, store.reads - before
	}
	first, reads := ask(writer, "")
	if reads != 1 || len(first.Entries) != 1 {
		t.Fatal("first", reads, first)
	}
	if same, reads := ask(writer, first.Revision); reads != 0 || !same.Unchanged {
		t.Fatal("unchanged", reads, same)
	}
	// A reader that holds nothing is given the same page.
	if again, reads := ask(writer, ""); reads != 0 || again.Revision != first.Revision || len(again.Entries) != 1 || len(s.held) != 1 {
		t.Fatal("asked anew", reads, again)
	}
	const second = "0000000000002-00000000-0000-4000-8000-000000000002"
	for _, step := range []struct {
		name, by string
		change   func()
	}{
		{"the files", writer, func() { store.state = "two" }},
		{"an append", writer, func() { appended(t, s, entry(t, 2, nil)) }},
		{"the log's own counts", writer, func() { s.count(audit.Counters{DroppedEntries: 1}) }},
		{"the owner's index", writer, func() {
			if _, err := s.Label(ctx, LabelCommand{Set: true, Workspaces: []Workspace{{ID: "workspace-1", Label: "one"}}}); err != nil {
				t.Fatal(err)
			}
		}},
		{"another reader", second, func() {}},
		// The same reader again, so that only the time differs.
		{"a clock set back", second, func() { now.now = now.now.Add(-time.Second) }},
		{"something aged out", second, func() { now.now = start.Add(audit.Day) }},
	} {
		step.change()
		if _, reads := ask(step.by, ""); reads != 1 {
			t.Fatal(step.name, reads)
		}
		// Past the time the read holds until, every answer is a read.
		if _, reads := ask(step.by, ""); reads != 0 && step.name != "something aged out" {
			t.Fatal(step.name, "not settled", reads)
		}
	}
	// What did not read whole, or whose files cannot be told, is read each time.
	now.now = start
	store.incomplete, store.state = true, "three"
	for range 2 {
		if _, reads := ask(writer, ""); reads != 1 {
			t.Fatal("incomplete", reads)
		}
	}
	store.incomplete, store.state = false, ""
	for range 2 {
		if _, reads := ask(writer, ""); reads != 1 {
			t.Fatal("untold", reads)
		}
	}
}

// A file can come and go while the log is read, and the read saw what the state
// told before it does not have.
func TestAReadOfAChangingLogStandsForNoState(t *testing.T) {
	s, store, _ := composed(t)
	ctx := context.Background()
	store.state = "one"
	appended(t, s, entry(t, 1, nil))
	ask := func() {
		t.Helper()
		if _, err := s.Snapshot(ctx, SnapshotQuery{Writer: writer}); err != nil {
			t.Fatal(err)
		}
	}
	store.during = func() { store.state = "two" }
	ask()
	store.state, store.during = "one", nil
	before := store.reads
	ask()
	ask()
	if store.reads != before+1 {
		t.Fatal(store.reads - before)
	}
}
