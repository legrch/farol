package audit

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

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

func TestADeltaHoldsWhatTheReaderLacks(t *testing.T) {
	s, store, _ := composed(t)
	for n := range 5 {
		appended(t, s, entry(t, n+1, nil))
	}
	window := &reader{}
	window.read(t, s, false)
	appended(t, s, entry(t, 6, nil))
	ctx := context.Background()
	next, err := s.Snapshot(ctx, SnapshotQuery{Writer: writer, Known: window.revision})
	if err != nil || next.Since != window.revision || len(next.Entries) != 2 || string(next.Entries[0]) != "[0,5]" {
		t.Fatal(err, next.Since, texts(next.Entries))
	}
	// An older revision than the one answered last is answered in full.
	appended(t, s, entry(t, 7, nil))
	if old, _ := s.Snapshot(ctx, SnapshotQuery{Writer: writer, Known: window.revision}); old.Since != "" || len(old.Entries) != 7 {
		t.Fatal("older", old.Since, len(old.Entries))
	}
	// So is a revision of another backend over the same log.
	window.read(t, s, false)
	other := New(Dependencies{Repository: store, Clock: &clock{start}, Limits: audit.Kept, Generation: "other", Gate: &sync.Mutex{}})
	got, _ := other.Snapshot(ctx, SnapshotQuery{Writer: writer, Known: window.revision})
	if got.Unchanged || got.Since != "" || len(got.Entries) != 7 || got.Revision == window.revision {
		t.Fatal("another backend", got.Unchanged, got.Since)
	}
	// A read held from an earlier state of the files is built on the newest.
	store.state = "a"
	window.read(t, s, false)
	earlier := window.revision
	// Another file, not another append through this service, which would end
	// what the held reads say of the log.
	store.state = "b"
	added := store.entries[0]
	added.ID = "88888888-0000-4000-8000-000000000001"
	store.entries = append(store.entries, added)
	window.read(t, s, false)
	store.state, store.entries = "a", store.entries[:len(store.entries)-1]
	before := store.reads
	if got := window.read(t, s, false); !got.delta || window.revision != earlier || store.reads != before || len(window.rows) != 7 {
		t.Fatal("back", got, window.revision, earlier, len(window.rows))
	}
	// A held read answered in full is the newest as well.
	store.state, store.entries = "b", append(store.entries, added)
	window.read(t, s, false)
	store.state, store.entries = "a", store.entries[:len(store.entries)-1]
	fresh := &reader{}
	fresh.read(t, s, false)
	store.state, store.entries = "c", append(store.entries, added)
	if got := fresh.read(t, s, false); !got.delta {
		t.Fatal("after a held read in full", got)
	}
	store.state, store.entries = "", store.entries[:len(store.entries)-1]
	window.read(t, s, false)
	// And a log of which no row stands.
	store.entries = store.entries[:0]
	appended(t, s, entry(t, 8, nil))
	if all, _ := s.Snapshot(ctx, SnapshotQuery{Writer: writer, Known: window.revision}); all.Since != "" || len(all.Entries) != 1 {
		t.Fatal("no row stands", all.Since)
	}
}

// A delta keeps its pages once the read it builds on is no longer held, and
// loses them with its own read.
func TestAPagedDeltaOutlivesItsBaseAndNotItsOwnRead(t *testing.T) {
	s, store, _ := composed(t)
	ctx := context.Background()
	appended(t, s, entry(t, 1, nil))
	appended(t, s, entry(t, 2, nil))
	base, err := s.Snapshot(ctx, SnapshotQuery{Writer: writer})
	if err != nil {
		t.Fatal(err)
	}
	const added = 100
	for n := range added {
		appended(t, s, entry(t, n+3, nil))
	}
	long := strings.Repeat("a&<> ", 800)
	for n := range added {
		store.entries[n+2].Target.RelativePath = &long
	}
	first, err := s.Snapshot(ctx, SnapshotQuery{Writer: writer, Known: base.Revision})
	if err != nil || first.Since != base.Revision || first.Next == "" {
		t.Fatal(first, err)
	}
	another := func(n int) {
		appended(t, s, entry(t, added+3+n, nil))
		if _, err := s.Snapshot(ctx, SnapshotQuery{Writer: writer}); err != nil {
			t.Fatal(err)
		}
	}
	for n := range heldLimit - 1 {
		another(n)
	}
	if slices.ContainsFunc(s.held, func(each audit.Held) bool { return each.Revision == base.Revision }) {
		t.Fatal("the base is still held")
	}
	next, err := s.Snapshot(ctx, SnapshotQuery{Writer: writer, Cursor: first.Next})
	if err != nil || next.Since != base.Revision || next.Revision != first.Revision || len(next.Entries) == 0 {
		t.Fatal(next, err)
	}
	another(heldLimit)
	if _, err := s.Snapshot(ctx, SnapshotQuery{Writer: writer, Cursor: first.Next}); !errors.Is(err, errExpired) {
		t.Fatal(err)
	}
}
