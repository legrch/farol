package process

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestColdReadClassifiesTheStoredResult(t *testing.T) {
	h := newConnectorHarness(t)
	leased, err := For(h.c, h.slot, nil).Lease(context.Background(), LeaseQuery{})
	if err != nil {
		t.Fatal(err)
	}
	query := ColdQuery{Lease: leased.Lease, OperationID: "operation", Request: OutputCommand{Handle: "h"}}
	if _, err := h.c.Cold(context.Background(), query); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("cold read without an observer")
	}
	h.d.Observe = func(Seal) (ObservationWorkspace, error) { return nil, errors.New("replaced") }
	stored := &storedDouble{}
	h.d.Journal = stored
	if _, err := NewConnector(h.d).Cold(context.Background(), query); failureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
		t.Fatal("absent stored result")
	}
	stored.err = errors.New("disk")
	if f := failureOf(t, func() error { _, err := NewConnector(h.d).Cold(context.Background(), query); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
		t.Fatal("unreadable stored result")
	}
	if len(stored.loads) != 2 || stored.loads[0] != (mutation.Identity{Scope: mutation.ScopeConnector, OperationID: "operation", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}) {
		t.Fatal("stored lookup crossed its identity", stored.loads)
	}
	// Any original owner beats cold disk bytes.
	h.stage("operation", Fixture{}.Attempt(), true)
	if f := failureOf(t, func() error { _, err := NewConnector(h.d).Cold(context.Background(), query); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || len(stored.loads) != 2 {
		t.Fatal("cold read passed a retained owner")
	}
}
