package ledger

import (
	"errors"
	"testing"
)

func TestDispose(t *testing.T) {
	ready := Recovery{Ready: true, Parent: SettledLedger}
	settled := Entry{Phase: Settled}
	for _, test := range []struct {
		name string
		r    Recovery
		list []Entry
		want Disposition
	}{
		{"empty", ready, nil, SettledLedger},
		{"settled", ready, []Entry{settled, {Phase: Settled, Process: &Process{}}}, SettledLedger},
		{"not ready", Recovery{Parent: SettledLedger}, nil, Unavailable},
		{"frozen", Recovery{Ready: true, Parent: SettledLedger, State: State{Frozen: true}}, nil, Unavailable},
		{"draining", Recovery{Ready: true, Parent: SettledLedger, State: State{Draining: true}}, nil, Unavailable},
		{"retired", Recovery{Ready: true, Parent: SettledLedger, State: State{Retired: errors.New("x")}}, nil, Unavailable},
		{"unexpected reservation", Recovery{Ready: true, Parent: SettledLedger, State: State{Reserved: true}}, nil, Unavailable},
		{"missing reservation", Recovery{Ready: true, Parent: SettledLedger, Reserved: true}, nil, Unavailable},
		{"held reservation", Recovery{Ready: true, Parent: SettledLedger, State: State{Reserved: true}, Reserved: true}, []Entry{settled}, SettledLedger},
		{"parent pending", Recovery{Ready: true, Parent: PendingOperation}, []Entry{{Missing: true}}, PendingOperation},
		{"parent unknown", Recovery{Ready: true, Parent: OperationUnknown}, nil, OperationUnknown},
		{"staging", Recovery{Ready: true, Parent: SettledLedger, Staging: true}, []Entry{settled}, PendingOperation},
		{"missing record", ready, []Entry{{Missing: true}}, OperationUnknown},
		{"pending", ready, []Entry{{Phase: Pending}}, PendingOperation},
		{"unsettled", ready, []Entry{{Phase: Unsettled}}, OperationUnknown},
		{"unknown after pending", ready, []Entry{{Phase: Pending}, {Phase: Unsettled}}, OperationUnknown},
		{"staging then unknown", Recovery{Ready: true, Parent: SettledLedger, Staging: true}, []Entry{{Phase: Unsettled}}, OperationUnknown},
		{"process unknown", ready, []Entry{{Phase: Settled, Process: &Process{Unknown: true}}}, OperationUnknown},
		{"process unknown and busy", ready, []Entry{{Phase: Pending, Process: &Process{Unknown: true, Busy: true}}}, OperationUnknown},
		{"process busy", ready, []Entry{{Phase: Unsettled, Process: &Process{Busy: true}}}, PendingOperation},
		{"process pending", ready, []Entry{{Phase: Pending, Process: &Process{}}}, PendingOperation},
		{"process unsettled", ready, []Entry{{Phase: Unsettled, Process: &Process{}}}, OperationUnknown},
	} {
		if got := Dispose(test.r, entries(test.list...)); got != test.want {
			t.Fatal(test.name, got)
		}
	}
}
