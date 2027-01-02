package audit

import (
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
)

func TestCountersKeepTheNewestRejections(t *testing.T) {
	var total Counters
	for _, kinds := range []string{"abc", "def"} {
		var add Counters
		add.WriteFailures, add.UnrecordedUncertainEntries = 1, 2
		for _, kind := range kinds {
			add.RecentRejections = append(add.RecentRejections, Rejection{Kind: string(kind)})
		}
		total.Add(add)
	}
	var kept []string
	for _, r := range total.RecentRejections {
		kept = append(kept, r.Kind)
	}
	if total.WriteFailures != 2 || total.UnrecordedUncertainEntries != 4 || !slices.Equal(kept, []string{"b", "c", "d", "e", "f"}) {
		t.Fatalf("%+v %v", total, kept)
	}
}

func TestADiagnosticsFileIsClosed(t *testing.T) {
	value, ok := ParseCounters([]byte(`{"writeFailures":1}`))
	if !ok || value.WriteFailures != 1 || value.DroppedEntries != 0 {
		t.Fatal("an older file is refused")
	}
	written := `{"unmappedCodes":1,"rejectedMetadata":2,"recentRejections":[{"kind":"unparsed","issues":[{"path":"(root)","code":"custom"}]}],"writeFailures":3,"droppedEntries":4,"unrecordedUncertainEntries":5}`
	value, ok = ParseCounters([]byte(written))
	if !ok || string(fields.Marshal(value)) != written {
		t.Fatalf("%s", fields.Marshal(value))
	}
	for _, bad := range []string{`{}`, `{"writeFailures":1,"more":1}`, `{"writeFailures":-1}`, `[]`, `{"writeFailures":0,"recentRejections":[{},{}]}`} {
		if _, ok := ParseCounters([]byte(bad)); ok {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestAStartWithItsObservationIsDropped(t *testing.T) {
	at := func(id string, when int64, life, phase string) Entry {
		e := Entry{
			ID: id,
			At: when,
		}
		if life != "" {
			e.Lifecycle = &Lifecycle{
				ID:    life,
				Phase: phase,
			}
		}
		return e
	}
	got := Settle([]Entry{at("s", 1, "a", "started"), at("o", 3, "a", "observed"), at("lone", 2, "b", "started"), at("c", 2, "", "")}, 10)
	var ids []string
	for _, e := range got {
		ids = append(ids, e.ID)
	}
	if !slices.Equal(ids, []string{"lone", "c", "o"}) {
		t.Fatalf("%v", ids)
	}
}

func TestATailIsCompletedOnlyByAReReadOfTheSameFragment(t *testing.T) {
	read := []byte("{\"a\":1}\n{\"b\"")
	offset, length, ok := Growing(read, int64(len(read)), int64(len(read))+5, Kept)
	if !ok || offset != 8 || length != int64(len(read))+5-8 {
		t.Fatal(offset, length, ok)
	}
	for _, c := range []struct {
		read  []byte
		size  int64
		after int64
	}{{read, 12, 12}, {read, 12, Kept.SegmentBytes + Slack + 1}, {nil, 0, 4}, {[]byte("x\n"), 2, 4}} {
		if _, _, ok := Growing(c.read, c.size, c.after, Kept); ok {
			t.Errorf("%+v grew", c)
		}
	}
	fragment, full := []byte(`{"b"`), []byte("{\"b\":2}\n")
	if got, ok := Completed(full, fragment, int64(len(full))); !ok || string(got) != `{"b":2}` {
		t.Fatal("not completed")
	}
	for name, c := range map[string]struct {
		tail   []byte
		length int64
	}{
		"short read":       {full, int64(len(full)) + 1},
		"no newline":       {fragment, 4},
		"another fragment": {[]byte("{\"c\":2}\n"), 8},
		"ends before":      {[]byte("{\n"), 2},
	} {
		if _, ok := Completed(c.tail, fragment, c.length); ok {
			t.Errorf("%s completed", name)
		}
	}
}

func held(revision string, entries ...string) Held {
	out := Held{Revision: revision}
	for _, each := range entries {
		out.Entries = append(out.Entries, []byte(each))
	}
	return out
}

func TestWrittenKeepsTheBytesOfARowThatReadsAsBefore(t *testing.T) {
	first, second := Entry{
		ID: "a",
		At: 1,
	}, Entry{
		ID: "b",
		At: 2,
	}
	last := Held{Rows: []Entry{first, second}}
	last.Entries = Written(last.Rows, Held{})
	changed := second
	changed.At = 3
	for name, c := range map[string]struct {
		rows []Entry
		same []bool
	}{
		"as read": {[]Entry{first, second}, []bool{true, true}},
		"moved":   {[]Entry{second, first}, []bool{true, true}},
		"changed": {[]Entry{first, changed}, []bool{true, false}},
		"new":     {[]Entry{{ID: "c"}, first}, []bool{false, true}},
	} {
		for n, got := range Written(c.rows, last) {
			kept := slices.ContainsFunc(last.Entries, func(each []byte) bool { return identical(each, got) })
			if string(got) != string(fields.Marshal(c.rows[n])) || kept != c.same[n] {
				t.Error(name, n, string(got), kept)
			}
		}
	}
}

func TestADeltaIsNamedRunsAndTheRest(t *testing.T) {
	base := held("1", "a", "b", "c")
	for name, c := range map[string]struct {
		read []int
		add  string
		want []string
	}{
		"a run and a new one": {[]int{0, 1, 2}, "d", []string{"[0,3]", "d"}},
		"two runs":            {[]int{1, 2, 0}, "", []string{"[1,2]", "[0,1]"}},
		"nothing shorter":     {[]int{0}, "", nil},
	} {
		var read Held
		for _, place := range c.read {
			read.Entries = append(read.Entries, base.Entries[place])
		}
		if c.add != "" {
			read.Entries = append(read.Entries, []byte(c.add))
		}
		var got []string
		for _, each := range Lacking(base, read) {
			got = append(got, string(each))
		}
		if !slices.Equal(got, c.want) {
			t.Error(name, got)
		}
	}
	if !Alike(base, base) || Alike(base, held("1", "a", "b", "c")) {
		t.Fatal("alike is of the very same bytes")
	}
}

func TestAPageIsCutAtItsRoomAndCarriesOn(t *testing.T) {
	long := strings.Repeat("&", pageRoom/6)
	read := held("r", long, long, "x")
	first := read.Page("", 0)
	if len(first.Entries) != 1 || first.Next != "r:1:" || sent([]byte("<\u2028")) != 13 {
		t.Fatal(len(first.Entries), first.Next, sent([]byte("<\u2028")))
	}
	for cursor, want := range map[string]int{
		"r:1:":  1,
		"r:2:":  1,
		"r:0:":  0,
		"r:3:":  0,
		"r:x:":  0,
		"s:1:":  0,
		"r:1:q": 0,
	} {
		page, ok := Further([]Held{read}, cursor)
		if ok != (want > 0) || ok && len(page.Entries) < want {
			t.Error(cursor, ok)
		}
	}
}
