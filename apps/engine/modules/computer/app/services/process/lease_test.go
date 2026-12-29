package process

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Without its journal a connector refuses as one without a ledger does, and a
// drain still counts the attempts the ledger holds.
func TestConnectorWithoutAJournalRefusesEveryOperation(t *testing.T) {
	h := newConnectorHarness(t)
	ctx := context.Background()
	leased, err := For(h.c, h.slot, nil).Lease(ctx, LeaseQuery{})
	if err != nil {
		t.Fatal(err)
	}
	h.d.Observe = func(Seal) (ObservationWorkspace, error) { return nil, errors.New("unused") }
	h.d.Journal = nil
	c := NewConnector(h.d)
	if c.ready() {
		t.Fatal("ready without a journal")
	}
	request := OutputCommand{Handle: "h"}
	selected := func(context.Context, Execution) (Prepared, ObservationWorkspace, error) { return nil, nil, nil }
	p := Fixture{CollectionDone: make(chan struct{})}.Attempt()
	for name, tc := range map[string]struct {
		call func() error
		code string
	}{
		"start": {func() error {
			_, err := For(c, h.slot, nil).Start(ctx, StartCommand{OperationID: "op", CallID: "call", Select: selected})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"read": {func() error {
			_, err := For(c, h.slot, nil).Read(ctx, ReadQuery{OperationID: "op", Request: request})
			return err
		}, "PROCESS_UNAVAILABLE"},
		"cold": {func() error {
			_, err := c.Cold(ctx, ColdQuery{Lease: leased.Lease, OperationID: "op", Request: request})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"cancel": {func() error {
			_, err := For(c, h.slot, nil).Cancel(ctx, CancelCommand{CancelOperationID: "c", OperationID: "op", Handle: "h"})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"retain": {func() error {
			_, err := c.Retain(ctx, RetainCommand{OperationID: "op", Attempt: p})
			return err
		}, "PROCESS_UNAVAILABLE"},
	} {
		if f := failureOf(t, tc.call()); f.Code != tc.code || f.Unknown {
			t.Error(name, f)
		}
	}
	if len(h.l.claims) != 0 || len(h.l.records) != 0 {
		t.Fatal("a refused operation was recorded", h.l.claims)
	}
	h.stage("op", p, false)
	bounded, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if _, err := c.Drain(bounded, DrainCommand{}); err == nil || commandsEnded(t, ctx, c, false) {
		t.Fatal("a running command was drained", err)
	}
}
