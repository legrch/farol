package ledger

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestDispose(t *testing.T) {
	ready := Recovery{
		Client: identity.ChatGPT,
		Ready:  true,
	}
	settled := Entry{
		Client: identity.ChatGPT,
		Phase:  Settled,
	}
	for _, test := range []struct {
		name string
		r    Recovery
		list []Entry
		want Disposition
	}{
		{"empty", ready, nil, SettledLedger},
		{"settled", ready, []Entry{settled, {Client: identity.ChatGPT, Phase: Settled, Process: &Process{}}}, SettledLedger},
		{"not ready", Recovery{}, nil, Unavailable},
		{"frozen", Recovery{
			Client: identity.ChatGPT,
			Ready:  true,
			State:  State{Frozen: true},
		}, nil, Unavailable},
		{"draining", Recovery{
			Client: identity.ChatGPT,
			Ready:  true,
			State:  State{Draining: true},
		}, nil, Unavailable},
		{"own drain", Recovery{
			Client: identity.ChatGPT,
			Ready:  true,
			State:  State{DrainingChatGPT: true},
		}, nil, Unavailable},
		{"foreign drain", Recovery{
			Client: identity.ChatGPT,
			Ready:  true,
			State:  State{DrainingClaudeLocal: true},
		}, nil, SettledLedger},
		{"retired", Recovery{
			Client: identity.ChatGPT,
			Ready:  true,
			State:  State{Retired: errors.New("x")},
		}, nil, Unavailable},
		{"unexpected reservation", Recovery{
			Client: identity.ChatGPT,
			Ready:  true,
			State:  State{Reserved: identity.ChatGPT},
		}, nil, Unavailable},
		{"missing reservation", Recovery{
			Client:   identity.ChatGPT,
			Ready:    true,
			Reserved: true,
		}, nil, Unavailable},
		{"held reservation", Recovery{
			Client:   identity.ChatGPT,
			Ready:    true,
			State:    State{Reserved: identity.ChatGPT},
			Reserved: true,
		}, []Entry{settled}, SettledLedger},
		{"missing record", ready, []Entry{{Missing: true}}, OperationUnknown},
		{"pending", ready, []Entry{{Client: identity.ChatGPT, Phase: Pending}}, PendingOperation},
		{"unsettled", ready, []Entry{{Client: identity.ChatGPT, Phase: Unsettled}}, OperationUnknown},
		{"unknown after pending", ready, []Entry{{
			Client: identity.ChatGPT,
			Phase:  Pending,
		}, {
			Client: identity.ChatGPT,
			Phase:  Unsettled,
		}}, OperationUnknown},
		{"process unknown", ready, []Entry{{
			Client:  identity.ChatGPT,
			Phase:   Settled,
			Process: &Process{Unknown: true},
		}}, OperationUnknown},
		{"process unknown and busy", ready, []Entry{{
			Client: identity.ChatGPT,
			Phase:  Pending,
			Process: &Process{
				Unknown: true,
				Busy:    true,
			},
		}}, OperationUnknown},
		{"process busy", ready, []Entry{{
			Client:  identity.ChatGPT,
			Phase:   Unsettled,
			Process: &Process{Busy: true},
		}}, PendingOperation},
		{"process pending", ready, []Entry{{
			Client:  identity.ChatGPT,
			Phase:   Pending,
			Process: &Process{},
		}}, PendingOperation},
		{"process unsettled", ready, []Entry{{
			Client:  identity.ChatGPT,
			Phase:   Unsettled,
			Process: &Process{},
		}}, OperationUnknown},
	} {
		if got := Dispose(test.r, entries(test.list...)); got != test.want {
			t.Fatal(test.name, got)
		}
	}
}

func TestRecoveryScope(t *testing.T) {
	for _, client := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		foreign := identity.ChatGPT
		if client == identity.ChatGPT {
			foreign = identity.ClaudeLocal
		}
		r := Recovery{
			Ready:  true,
			Client: client,
		}
		for _, test := range []struct {
			entry Entry
			want  Disposition
		}{
			{Entry{
				Client: foreign,
				Phase:  Pending,
			}, SettledLedger},
			{Entry{
				Client: foreign,
				Phase:  Unsettled,
			}, SettledLedger},
			{Entry{
				Client:  foreign,
				Phase:   Settled,
				Process: &Process{Unknown: true},
			}, SettledLedger},
			{Entry{
				Client: foreign,
				Phase:  Pending,
				Edit:   &Edit{},
			}, PendingOperation},
			{Entry{
				Phase: Unsettled,
				Edit:  &Edit{},
			}, OperationUnknown},
			{Entry{
				Client:  foreign,
				Missing: true,
			}, OperationUnknown},
			{Entry{
				Client: "invalid",
				Phase:  Settled,
			}, OperationUnknown},
			{Entry{Phase: Pending}, OperationUnknown},
			{Entry{
				Client: client,
				Phase:  Pending,
			}, PendingOperation},
			{Entry{
				Client: client,
				Phase:  Unsettled,
			}, OperationUnknown},
		} {
			if got := Dispose(r, entries(test.entry)); got != test.want {
				t.Errorf("%s sees %+v as %s, want %s", client, test.entry, got, test.want)
			}
		}
	}
	if Dispose(Recovery{Ready: true}, entries()) != Unavailable {
		t.Error("an unnamed client judged the ledger")
	}
}
