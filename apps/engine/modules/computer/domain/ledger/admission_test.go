package ledger

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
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
		{State{
			Frozen:   true,
			Draining: true,
		}, Admitted},
		{State{Reserved: identity.ChatGPT}, Reserved},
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
		{State{Reserved: identity.ChatGPT}, true, Capacity, Reserved},
		{State{
			Frozen:   true,
			Reserved: identity.ChatGPT,
		}, true, Capacity, Frozen},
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
		{State{Reserved: identity.ChatGPT}, true, Capacity, Reserved},
		{State{
			Frozen:   true,
			Reserved: identity.ChatGPT,
		}, true, Capacity, Frozen},
	} {
		if got := AdmitConnectorMutation(test.state, identity.ChatGPT, test.exists, test.size); got != test.want {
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
		{State{}, []Entry{{
			Client: identity.ChatGPT,
			Phase:  Pending,
		}, {
			Client: identity.ChatGPT,
			Phase:  Settled,
		}, {Missing: true}}, false, 0, Admitted},
		{State{}, nil, false, Capacity - 1, Admitted},
		{State{}, nil, false, Capacity, Exhausted},
		{State{}, nil, true, Capacity, Exists},
		{State{Reserved: identity.ChatGPT}, nil, true, Capacity, Reserved},
		{State{
			Draining: true,
			Reserved: identity.ChatGPT,
		}, nil, true, Capacity, Draining},
		{State{
			Frozen:   true,
			Draining: true,
		}, nil, true, Capacity, Frozen},
	} {
		if got := AdmitConnectorProcess(test.state, identity.ChatGPT, entries(test.list...), test.exists, test.size, "one", true); got != test.want {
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
		{State{Reserved: identity.ChatGPT}, true},
	} {
		if got := StartBlocked(test.state, identity.ChatGPT); got != test.want {
			t.Fatal(test, got)
		}
	}
}

func TestFullCommandCapacity(t *testing.T) {
	own := &Process{
		Full:          true,
		ParticipantID: "one",
	}
	list := []Entry{{
		Client:  identity.ChatGPT,
		Phase:   Pending,
		Process: &Process{ParticipantID: "one"},
	}, {
		Client:  identity.ChatGPT,
		Phase:   Settled,
		Process: own,
	}, {
		Client: identity.ChatGPT,
		Phase:  Pending,
	}, {
		Client:  identity.ChatGPT,
		Phase:   Pending,
		Process: &Process{ParticipantID: "two"},
	}}
	for i := 0; i < MaximumCommandsPerParticipant; i++ {
		if AdmitConnectorProcess(State{}, identity.ChatGPT, entries(list...), false, len(list), "one", true) != Admitted {
			t.Fatal("counted an unrelated or settled attempt", i)
		}
		list = append(list, Entry{
			Client:  identity.ChatGPT,
			Phase:   Pending,
			Process: own,
		})
	}
	list[len(list)-1] = Entry{
		Client: identity.ChatGPT,
		Phase:  Unsettled,
		Process: &Process{
			Full:          true,
			ParticipantID: "one",
			Unknown:       true,
		},
	}
	if AdmitConnectorProcess(State{}, identity.ChatGPT, entries(list...), false, len(list), "one", true) != AtCapacity || AdmitConnectorProcess(State{}, identity.ChatGPT, entries(list...), false, len(list), "two", true) != Admitted {
		t.Fatal("lost participant isolation or released an unknown attempt")
	}
	if AdmitConnectorProcess(State{}, identity.ClaudeLocal, entries(list...), false, len(list), "one", true) != Admitted {
		t.Fatal("another client's unfinished commands consumed the allowance")
	}
}

func TestWorkspaceCapacityIgnoresFullAllowance(t *testing.T) {
	for _, full := range []bool{false, true} {
		var list []Entry
		for range MaximumCommandsPerParticipant {
			list = append(list, Entry{
				Client: identity.ChatGPT,
				Phase:  Pending,
				Process: &Process{
					ParticipantID: "one",
					Full:          full,
				},
			})
		}
		if AdmitConnectorProcess(State{}, identity.ChatGPT, entries(list...), false, len(list), "one", false) != Admitted {
			t.Fatal("workspace refused", full)
		}
	}
}

func TestConnectorReservationScope(t *testing.T) {
	for _, client := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		s := State{Reserved: client}
		if CheckSettings(s) != Reserved || AdmitSettings(s, false, 0) != Reserved {
			t.Fatal("Settings crossed a reservation", client)
		}
		other := identity.ChatGPT
		if client == identity.ChatGPT {
			other = identity.ClaudeLocal
		}
		if AdmitConnectorMutation(s, other, false, 0) != Admitted || AdmitConnectorProcess(s, other, entries(), false, 0, "one", false) != Admitted || StartBlocked(s, other) {
			t.Fatal("a reservation blocked the other connector", client)
		}
		if AdmitConnectorMutation(s, other, true, 1) != Exists || AdmitConnectorProcess(s, other, entries(), true, 1, "one", false) != Exists {
			t.Fatal("a foreign reservation hid an ID collision")
		}
	}
}

func TestProcessDrainIsScopedAndIncludesUnknownAdmissions(t *testing.T) {
	for _, owner := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		s := State{
			DrainingChatGPT:     owner == identity.ChatGPT,
			DrainingClaudeLocal: owner == identity.ClaudeLocal,
		}
		for _, caller := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal, "", "invalid"} {
			want := Draining
			if caller.Valid() && caller != owner {
				want = Admitted
			}
			if got := AdmitConnectorProcess(s, caller, entries(), false, 0, "one", false); got != want || StartBlocked(s, caller) != (want == Draining) {
				t.Fatal("wrong process admission", owner, caller, got)
			}
			if AdmitConnectorMutation(s, caller, false, 0) != Admitted {
				t.Fatal("drain blocked a mutation", owner, caller)
			}
			if !(State{Draining: true}).DrainingFor(caller) {
				t.Fatal("global drain missed an admission", caller)
			}
		}
	}
}
