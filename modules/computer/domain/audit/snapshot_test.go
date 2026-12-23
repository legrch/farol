package audit

import (
	"slices"
	"testing"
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
	if !ok || string(Marshal(value)) != written {
		t.Fatalf("%s", Marshal(value))
	}
	for _, bad := range []string{`{}`, `{"writeFailures":1,"more":1}`, `{"writeFailures":-1}`, `[]`, `{"writeFailures":0,"recentRejections":[{},{}]}`} {
		if _, ok := ParseCounters([]byte(bad)); ok {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestAStartWithItsObservationIsDropped(t *testing.T) {
	at := func(id string, when int64, life, phase string) Entry {
		e := Entry{ID: id, At: when}
		if life != "" {
			e.Lifecycle = &Lifecycle{ID: life, Phase: phase}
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
		read        []byte
		size, after int64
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
	}{"short read": {full, int64(len(full)) + 1}, "no newline": {fragment, 4}, "another fragment": {[]byte("{\"c\":2}\n"), 8}, "ends before": {[]byte("{\n"), 2}} {
		if _, ok := Completed(c.tail, fragment, c.length); ok {
			t.Errorf("%s completed", name)
		}
	}
}
