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
		state State
		want  Refusal
	}{
		{State{}, Admitted},
		{State{Frozen: true, Draining: true}, Admitted},
		{State{Reserved: true}, Reserved},
	} {
		if got := CheckSettings(test.state); got != test.want {
			t.Fatal(test, got)
		}
	}
}

func TestAdmitSettingsOrder(t *testing.T) {
	for _, test := range []struct {
		state  State
		exists bool
		size   int
		want   Refusal
	}{
		{State{}, false, 0, Admitted},
		{State{}, false, Capacity - 1, Admitted},
		{State{Draining: true}, false, 0, Admitted},
		{State{}, false, Capacity, Exhausted},
		{State{}, true, Capacity, Exists},
		{State{Reserved: true}, true, Capacity, Reserved},
		{State{Frozen: true, Reserved: true}, true, Capacity, Frozen},
	} {
		if got := AdmitSettings(test.state, test.exists, test.size); got != test.want {
			t.Fatal(test, got)
		}
	}
}

func TestAdmitConnectorMutationOrder(t *testing.T) {
	for _, test := range []struct {
		state  State
		exists bool
		size   int
		want   Refusal
	}{
		{State{}, false, 0, Admitted},
		{State{Draining: true}, false, Capacity - 1, Admitted},
		{State{}, false, Capacity, Exhausted},
		{State{}, true, Capacity, Exists},
		{State{Reserved: true}, true, Capacity, Reserved},
		{State{Frozen: true, Reserved: true}, true, Capacity, Frozen},
	} {
		if got := AdmitConnectorMutation(test.state, test.exists, test.size); got != test.want {
			t.Fatal(test, got)
		}
	}
}

func TestAdmitConnectorProcessOrder(t *testing.T) {
	for _, test := range []struct {
		state  State
		list   []Entry
		exists bool
		size   int
		want   Refusal
	}{
		{State{}, []Entry{{Phase: Pending}, {Phase: Settled}, {Missing: true}}, false, 0, Admitted},
		{State{}, nil, false, Capacity - 1, Admitted},
		{State{}, nil, false, Capacity, Exhausted},
		{State{}, nil, true, Capacity, Exists},
		{State{Reserved: true}, nil, true, Capacity, Reserved},
		{State{Draining: true, Reserved: true}, nil, true, Capacity, Draining},
		{State{Frozen: true, Draining: true}, nil, true, Capacity, Frozen},
	} {
		if got := AdmitConnectorProcess(test.state, entries(test.list...), test.exists, test.size, "one", true); got != test.want {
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
		if AdmitConnectorProcess(State{}, entries(list...), false, len(list), "one", true) != Admitted {
			t.Fatal("counted an unrelated or settled attempt", i)
		}
		list = append(list, Entry{Phase: Pending, Process: own})
	}
	list[len(list)-1] = Entry{Phase: Unsettled, Process: &Process{Full: true, ParticipantID: "one", Unknown: true}}
	if AdmitConnectorProcess(State{}, entries(list...), false, len(list), "one", true) != AtCapacity || AdmitConnectorProcess(State{}, entries(list...), false, len(list), "two", true) != Admitted {
		t.Fatal("lost participant isolation or released an unknown attempt")
	}
}

func TestWorkspaceCapacityIgnoresFullAllowance(t *testing.T) {
	for _, full := range []bool{false, true} {
		var list []Entry
		for range MaximumCommandsPerParticipant {
			list = append(list, Entry{Phase: Pending, Process: &Process{ParticipantID: "one", Full: full}})
		}
		if AdmitConnectorProcess(State{}, entries(list...), false, len(list), "one", false) != Admitted {
			t.Fatal("workspace refused", full)
		}
	}
}
