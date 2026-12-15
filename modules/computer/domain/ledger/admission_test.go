package ledger

import "testing"

func entries(list ...Entry) Entries {
	return func(yield func(Entry) bool) {
		for _, e := range list {
			if !yield(e) {
				return
			}
		}
	}
}

func TestCheckSettings(t *testing.T) {
	for _, test := range []struct {
		state   State
		staging bool
		want    Refusal
	}{
		{State{}, false, Admitted},
		{State{Frozen: true, Draining: true}, false, Admitted},
		{State{Reserved: true}, true, Reserved},
		{State{}, true, Staging},
	} {
		if got := CheckSettings(test.state, test.staging); got != test.want {
			t.Fatal(test, got)
		}
	}
}

func TestAdmitSettingsOrder(t *testing.T) {
	for _, test := range []struct {
		state   State
		staging bool
		exists  bool
		size    int
		want    Refusal
	}{
		{State{}, false, false, 0, Admitted},
		{State{}, false, false, Capacity - 1, Admitted},
		{State{Draining: true}, false, false, 0, Admitted},
		{State{}, false, false, Capacity, Exhausted},
		{State{}, false, true, Capacity, Exists},
		{State{}, true, true, Capacity, Staging},
		{State{Reserved: true}, true, true, Capacity, Reserved},
		{State{Frozen: true, Reserved: true}, true, true, Capacity, Frozen},
	} {
		if got := AdmitSettings(test.state, test.staging, test.exists, test.size); got != test.want {
			t.Fatal(test, got)
		}
	}
}

func TestScratchPending(t *testing.T) {
	pendingScratch := Entry{Phase: Pending, Scratch: true}
	for _, test := range []struct {
		stage bool
		list  []Entry
		want  bool
	}{
		{false, nil, false},
		{true, nil, true},
		{false, []Entry{{Phase: Pending}, {Phase: Settled, Scratch: true}, {Missing: true, Scratch: true}}, false},
		{false, []Entry{{Phase: Settled}, pendingScratch, {Phase: Unsettled}}, true},
	} {
		if got := ScratchPending(test.stage, entries(test.list...)); got != test.want {
			t.Fatal(test, got)
		}
	}
}
