package ledger

import (
	"errors"
	"testing"
)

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

func TestAdmitConnectorMutationOrder(t *testing.T) {
	for _, test := range []struct {
		state   State
		staging bool
		exists  bool
		size    int
		want    Refusal
	}{
		{State{}, false, false, 0, Admitted},
		{State{Draining: true}, false, false, Capacity - 1, Admitted},
		{State{}, false, false, Capacity, Exhausted},
		{State{}, false, true, Capacity, Exists},
		{State{Reserved: true}, false, true, Capacity, Reserved},
		{State{Frozen: true, Reserved: true}, false, true, Capacity, Frozen},
		{State{Frozen: true, Reserved: true}, true, true, Capacity, Staging},
	} {
		if got := AdmitConnectorMutation(test.state, test.staging, test.exists, test.size); got != test.want {
			t.Fatal(test, got)
		}
	}
}

func TestAdmitConnectorProcessOrder(t *testing.T) {
	staged := []Entry{{Phase: Settled}, {Phase: Pending, Scratch: true}}
	settled := []Entry{{Phase: Pending}, {Phase: Settled, Scratch: true}, {Missing: true, Scratch: true}}
	for _, test := range []struct {
		state   State
		staging bool
		list    []Entry
		exists  bool
		size    int
		want    Refusal
	}{
		{State{}, false, settled, false, 0, Admitted},
		{State{}, false, nil, false, Capacity - 1, Admitted},
		{State{}, false, nil, false, Capacity, Exhausted},
		{State{}, false, nil, true, Capacity, Exists},
		{State{Reserved: true}, false, nil, true, Capacity, Reserved},
		{State{Draining: true, Reserved: true}, false, nil, true, Capacity, Draining},
		{State{Frozen: true, Draining: true}, false, nil, true, Capacity, Frozen},
		{State{Frozen: true}, false, staged, true, Capacity, Staging},
		{State{Frozen: true}, true, nil, true, Capacity, Staging},
	} {
		if got := AdmitConnectorProcess(test.state, test.staging, entries(test.list...), test.exists, test.size, "one", true); got != test.want {
			t.Fatal(test, got)
		}
	}
}

func TestStartBlocked(t *testing.T) {
	for _, test := range []struct {
		state State
		want  bool
	}{
		{State{}, false},
		{State{Retired: errors.New("retired")}, false},
		{State{Frozen: true}, true},
		{State{Draining: true}, true},
		{State{Reserved: true}, true},
	} {
		if got := StartBlocked(test.state); got != test.want {
			t.Fatal(test, got)
		}
	}
}

func TestFullCommandCapacity(t *testing.T) {
	own := &Process{Full: true, ParticipantID: "one"}
	list := []Entry{{Phase: Pending, Process: &Process{ParticipantID: "one"}}, {Phase: Settled, Process: own}, {Phase: Pending}, {Phase: Pending, Process: &Process{ParticipantID: "two"}}}
	for i := 0; i < MaximumCommandsPerParticipant; i++ {
		if AdmitConnectorProcess(State{}, false, entries(list...), false, len(list), "one", true) != Admitted {
			t.Fatal("counted an unrelated or settled attempt", i)
		}
		list = append(list, Entry{Phase: Pending, Process: own})
	}
	list[len(list)-1] = Entry{Phase: Unsettled, Process: &Process{Full: true, ParticipantID: "one", Unknown: true}}
	if AdmitConnectorProcess(State{}, false, entries(list...), false, len(list), "one", true) != AtCapacity || AdmitConnectorProcess(State{}, false, entries(list...), false, len(list), "two", true) != Admitted {
		t.Fatal("lost participant isolation or released an unknown attempt")
	}
}

func TestWorkspaceCapacityIgnoresFullAllowance(t *testing.T) {
	for _, full := range []bool{false, true} {
		var list []Entry
		for range MaximumCommandsPerParticipant {
			list = append(list, Entry{Phase: Pending, Process: &Process{ParticipantID: "one", Full: full}})
		}
		if AdmitConnectorProcess(State{}, false, entries(list...), false, len(list), "one", false) != Admitted {
			t.Fatal("workspace refused", full)
		}
	}
}
