package process

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Without its journal a connector refuses as one without a ledger does, and a
// drain still counts the attempts the ledger holds.
func TestConnectorWithoutAJournalRefusesEveryOperation(t *testing.T) {
	h := newConnectorHarness(t)
	ctx := context.Background()
	lease, err := For(h.c, h.slot, nil).lease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.d.Observe = func(processdomain.Seal) (client.ObservationWorkspace, error) { return nil, errors.New("unused") }
	h.d.Journal = nil
	c := NewConnector(h.d)
	if c.ready() {
		t.Fatal("ready without a journal")
	}
	request := OutputCommand{Handle: "h"}
	selected := func(context.Context, capability.Execution) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, nil
	}
	p := staged{CollectionDone: make(chan struct{})}.Attempt()
	for name, tc := range map[string]struct {
		call func() error
		code string
	}{
		"start": {func() error {
			_, err := For(c, h.slot, nil).ForStart(selected).Start(ctx, StartCommand{OperationID: "op", CallID: "call"})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"read": {func() error {
			_, err := For(c, h.slot, nil).Read(ctx, ReadQuery{OperationID: "op", Request: request})
			return err
		}, "PROCESS_UNAVAILABLE"},
		"cold": {func() error {
			_, err := c.cold(ctx, lease, ReadQuery{OperationID: "op", Request: request})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"cancel": {func() error {
			_, err := For(c, h.slot, nil).Cancel(ctx, CancelCommand{CancelOperationID: "c", OperationID: "op", Handle: "h"})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"retain": {func() error {
			return p.retain(ctx, c, "op")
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
	if _, err := c.Drain(bounded, DrainCommand{}); err == nil {
		t.Fatal("a running command was drained", err)
	}
}
