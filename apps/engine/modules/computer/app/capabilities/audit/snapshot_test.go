package audit

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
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
	first, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  "",
		Cursor: "",
	})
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
		if result, err = s.Snapshot(ctx, capabilityport.SnapshotParams{
			Writer: writer,
			Known:  "",
			Cursor: result.Next,
		}); err != nil {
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

func TestAPageNoLongerHeldIsRefused(t *testing.T) {
	s, _, _ := composed(t)
	ctx := context.Background()
	var revisions []string
	for n := range heldLimit + 1 {
		appended(t, s, entry(t, n+1, nil))
		got, _ := s.Snapshot(ctx, capabilityport.SnapshotParams{
			Writer: "",
			Known:  "",
			Cursor: "",
		})
		revisions = append(revisions, got.Revision)
	}
	for _, cursor := range []string{revisions[0] + ":1", revisions[4] + ":9", revisions[4] + ":x", "none:1"} {
		if _, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
			Writer: "",
			Known:  "",
			Cursor: cursor,
		}); !errors.Is(err, errExpired) {
			t.Error(cursor, err)
		}
	}
	if got, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: "",
		Known:  "",
		Cursor: revisions[4] + ":1",
	}); err != nil || len(got.Entries) != 4 {
		t.Fatal(got, err)
	}
}

func TestTheReadersAndTheOwnersFilesAreNotCountedTwice(t *testing.T) {
	s, store, _ := composed(t)
	store.counters = map[string]audit.Counters{
		writer:  {WriteFailures: 5},
		"other": {WriteFailures: 2},
		"owner": {WriteFailures: 100},
	}
	s.own.WriteFailures = 1
	got, _ := s.Snapshot(context.Background(), capabilityport.SnapshotParams{
		Writer: writer,
		Known:  "",
		Cursor: "",
	})
	if counters, ok := audit.ParseCounters(got.Counters); !ok || counters.WriteFailures != 3 {
		t.Fatalf("%s %v", got.Counters, store.excluded)
	}
}

// While the log is in the state of a held read it is answered from that read;
// anything the answer depends on ends that.
func TestALogInTheStateOfAReadIsNotReadAgain(t *testing.T) {
	s, store, now := composed(t)
	ctx := context.Background()
	store.state = "one"
	appended(t, s, entry(t, 1, nil))
	ask := func(by, known string) (*audit.Page, int) {
		t.Helper()
		before := store.reads
		result, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
			Writer: by,
			Known:  known,
			Cursor: "",
		})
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
		name   string
		by     string
		change func()
	}{
		{"the files", writer, func() { store.state = "two" }},
		{"an append", writer, func() { appended(t, s, entry(t, 2, nil)) }},
		{"the log's own counts", writer, func() { s.count(audit.Counters{DroppedEntries: 1}) }},
		{"the owner's index", writer, func() {
			if _, err := s.Label(ctx, capabilityport.LabelParams{
				Set:        true,
				Workspaces: []audit.Label{{WorkspaceID: "workspace-1", Label: "one"}},
			}); err != nil {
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
		if _, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
			Writer: writer,
			Known:  "",
			Cursor: "",
		}); err != nil {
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

// reader holds the rows as the desktop does: it names its revision and applies
// what it is answered.
type reader struct {
	revision string
	rows     [][]byte
}

// answered is how one read of a reader went.
type answered struct {
	unchanged bool
	delta     bool
	pages     int
}

// read asks for what the reader lacks and takes every page of it. An answer
// that is lost leaves the reader as it was.
func (r *reader) read(t *testing.T, s *Capability, lost bool) answered {
	t.Helper()
	ctx := context.Background()
	page, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  r.revision,
		Cursor: "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if page.Unchanged {
		return answered{unchanged: true}
	}
	out := answered{
		delta: page.Since != "",
		pages: 1,
	}
	if out.delta && page.Since != r.revision {
		t.Fatal("built on rows not held", page.Since, r.revision)
	}
	parts := slices.Clone(page.Entries)
	for page.Next != "" {
		since := page.Since
		if page, err = s.Snapshot(ctx, capabilityport.SnapshotParams{
			Writer: writer,
			Known:  "",
			Cursor: page.Next,
		}); err != nil || page.Since != since {
			t.Fatal(err)
		}
		parts, out.pages = append(parts, page.Entries...), out.pages+1
	}
	if lost {
		return out
	}
	rows := parts
	if out.delta {
		rows = nil
		for _, part := range parts {
			var run []int
			if part[0] != '[' {
				rows = append(rows, part)
			} else if json.Unmarshal(part, &run) != nil || len(run) != 2 {
				t.Fatal(string(part))
			} else {
				rows = append(rows, r.rows[run[0]:run[0]+run[1]]...)
			}
		}
	}
	r.revision, r.rows = page.Revision, rows
	return out
}

func texts(rows [][]byte) []string {
	var out []string
	for _, row := range rows {
		out = append(out, string(row))
	}
	return out
}

func TestEveryAnswerTellsTheNamesItWasResolvedUnder(t *testing.T) {
	s, store, _ := composed(t)
	appended(t, s, entry(t, 1, nil))
	ctx := context.Background()
	ask := func(known string) *audit.Page {
		result, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
			Writer: writer,
			Known:  known,
			Cursor: "",
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := ask("")
	if first.Names != audit.Names(store.labels) {
		t.Fatal("saved", first.Names)
	}
	// Names that did not reach the disk are the ones resolved under.
	store.failSave = true
	told, err := s.Label(ctx, capabilityport.LabelParams{
		Set:        true,
		Workspaces: []audit.Label{{WorkspaceID: "w9", Label: "Nine"}},
	})
	if err != nil || told.Saved {
		t.Fatal(err, told)
	}
	want := audit.Names([]audit.Label{{WorkspaceID: "w9", Label: "Nine"}})
	next := ask(first.Revision)
	if next.Names != want {
		t.Fatal("unsaved", next.Names)
	}
	if still := ask(next.Revision); !still.Unchanged || still.Names != want {
		t.Fatal("unchanged", still.Unchanged, still.Names)
	}
}

func TestAnUnchangedLogIsNotSentAgain(t *testing.T) {
	s, store, _ := composed(t)
	ctx := context.Background()
	appended(t, s, entry(t, 1, nil))
	first, _ := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  "",
		Cursor: "",
	})
	same, _ := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  first.Revision,
		Cursor: "",
	})
	if !same.Unchanged || len(same.Entries) != 0 || len(s.held) != 1 {
		t.Fatal(same)
	}
	store.corrupt = 1
	changed, _ := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  first.Revision,
		Cursor: "",
	})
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
	next, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  window.revision,
		Cursor: "",
	})
	if err != nil || next.Since != window.revision || len(next.Entries) != 2 || string(next.Entries[0]) != "[0,5]" {
		t.Fatal(err, next.Since, texts(next.Entries))
	}
	// An older revision than the one answered last is answered in full.
	appended(t, s, entry(t, 7, nil))
	if old, _ := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  window.revision,
		Cursor: "",
	}); old.Since != "" || len(old.Entries) != 7 {
		t.Fatal("older", old.Since, len(old.Entries))
	}
	// So is a revision of another backend over the same log.
	window.read(t, s, false)
	other := New(Deps{
		Repository: store,
		Clock:      &clock{start},
		Limits:     audit.Kept,
		Generation: "other",
		Gate:       &sync.Mutex{},
	})
	got, _ := other.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  window.revision,
		Cursor: "",
	})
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
	if all, _ := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  window.revision,
		Cursor: "",
	}); all.Since != "" || len(all.Entries) != 1 {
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
	base, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  "",
		Cursor: "",
	})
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
	first, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  base.Revision,
		Cursor: "",
	})
	if err != nil || first.Since != base.Revision || first.Next == "" {
		t.Fatal(first, err)
	}
	another := func(n int) {
		appended(t, s, entry(t, added+3+n, nil))
		if _, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
			Writer: writer,
			Known:  "",
			Cursor: "",
		}); err != nil {
			t.Fatal(err)
		}
	}
	for n := range heldLimit - 1 {
		another(n)
	}
	if slices.ContainsFunc(s.held, func(each audit.Held) bool { return each.Revision == base.Revision }) {
		t.Fatal("the base is still held")
	}
	next, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  "",
		Cursor: first.Next,
	})
	if err != nil || next.Since != base.Revision || next.Revision != first.Revision || len(next.Entries) == 0 {
		t.Fatal(next, err)
	}
	another(heldLimit)
	if _, err := s.Snapshot(ctx, capabilityport.SnapshotParams{
		Writer: writer,
		Known:  "",
		Cursor: first.Next,
	}); !errors.Is(err, errExpired) {
		t.Fatal(err)
	}
}

// retained is every row of the log as it reads now, past all that is held.
func retained(s *Capability) []string {
	var out []string
	for _, entry := range s.read(s.current(), writer).Entries {
		out = append(out, string(fields.Marshal(entry)))
	}
	return out
}

// Whatever is written, dropped, rewritten or renamed, over lost answers, more
// pages than one and a backend that starts again, a reader that applies what it
// is answered holds the log as a full read does.
func TestAReaderOfDeltasHoldsTheLog(t *testing.T) {
	for seed := range uint64(4) {
		pick := rand.New(rand.NewPCG(seed, 7)).IntN
		s, store, now := composed(t)
		window, rows, backend := &reader{}, 0, 0
		// Long paths, so that the log and a large delta take several pages.
		long := strings.Repeat("a&<> ", 800)
		add := func(at int) {
			rows++
			appended(t, s, entry(t, rows, map[string]any{"at": start.UnixMilli() + int64(at)}))
			if pick(3) == 0 {
				store.entries[len(store.entries)-1].Target.RelativePath = &long
			}
		}
		for range 150 {
			add(rows)
		}
		rewrite := func(at int) {
			duration := int64(pick(1000))
			store.entries[at].DurationMs = &duration
		}
		writes := []func(){
			func() { add(rows) },
			func() { add(pick(rows)) },
			func() { rewrite(pick(len(store.entries))) },
			func() {
				at := pick(len(store.entries))
				store.entries = slices.Delete(store.entries, at, at+1)
			},
			func() {
				store.entries = store.entries[1+pick(3):]
				add(rows)
			},
			func() {
				for at := range store.entries {
					if pick(2) == 0 {
						rewrite(at)
					}
				}
			},
			func() {
				if pick(4) == 0 {
					for at := range store.entries {
						rewrite(at)
					}
				}
			},
			func() {
				if _, err := s.Label(context.Background(), capabilityport.LabelParams{
					Set: true,
					Workspaces: []audit.Label{{
						WorkspaceID: "w",
						Label:       strconv.Itoa(pick(3)),
					}},
				}); err != nil {
					t.Fatal(err)
				}
			},
			func() { store.counters = map[string]audit.Counters{"other": {WriteFailures: int64(pick(3))}} },
			// The files can be told or not.
			func() { store.state = []string{"", "told"}[pick(2)] },
			func() { now.now = start.Add(time.Duration(pick(3)) * time.Second) },
			func() {},
		}
		var seen struct {
			unchanged  int
			delta      int
			full       int
			paged      int
			pagedDelta int
			lost       int
			restarted  int
		}
		for step := range 300 {
			for range 1 + pick(3) {
				writes[pick(len(writes))]()
				if len(store.entries) < 20 {
					for range 100 {
						add(rows)
					}
				}
			}
			if pick(30) == 0 {
				backend++
				seen.restarted++
				s = New(Deps{
					Repository: store,
					Clock:      now,
					Limits:     audit.Kept,
					Generation: "backend" + strconv.Itoa(backend),
					Gate:       &sync.Mutex{},
				})
			}
			// Where the state is told it must move with the rows, which this
			// log in memory does not do by itself.
			if store.state != "" {
				store.state = strconv.Itoa(step)
			}
			lost := pick(10) == 0
			got := window.read(t, s, lost)
			switch {
			case lost:
				seen.lost++
				continue
			case got.unchanged:
				seen.unchanged++
			case got.delta:
				seen.delta++
				if got.pages > 1 {
					seen.pagedDelta++
				}
			default:
				seen.full++
				if got.pages > 1 {
					seen.paged++
				}
			}
			if want := retained(s); !slices.Equal(texts(window.rows), want) {
				t.Fatal(seed, step, len(window.rows), len(want))
			}
		}
		if seen.unchanged == 0 || seen.delta < 100 || seen.full == 0 || seen.paged == 0 || seen.pagedDelta == 0 || seen.lost == 0 || seen.restarted == 0 {
			t.Fatalf("seed %d took not every way: %+v", seed, seen)
		}
	}
}

func TestAPagesCountsKeepTheirBytes(t *testing.T) {
	s, store, _ := composed(t)
	ask := func() string {
		got, err := s.Snapshot(context.Background(), capabilityport.SnapshotParams{
			Writer: writer,
			Known:  "",
			Cursor: "",
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(got.Counters)
	}
	if got, want := ask(), `{"unmappedCodes":0,"rejectedMetadata":0,"recentRejections":[],"writeFailures":0,"droppedEntries":0,"unrecordedUncertainEntries":0}`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	s.own = audit.Counters{
		UnmappedCodes:    1,
		RejectedMetadata: 2,
		RecentRejections: []audit.Rejection{{
			Kind: "<a>&",
			Issues: []audit.Issue{{
				Path: "(root)",
				Code: "custom",
			}},
		}},
		WriteFailures:              3,
		DroppedEntries:             4,
		UnrecordedUncertainEntries: 5,
	}
	store.corrupt = 1
	if got, want := ask(), `{"unmappedCodes":1,"rejectedMetadata":2,"recentRejections":[{"kind":"<a>&","issues":[{"path":"(root)","code":"custom"}]}],"writeFailures":3,"droppedEntries":4,"unrecordedUncertainEntries":5}`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}
