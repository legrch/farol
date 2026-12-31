package process

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestColdReadClassifiesTheStoredResult(t *testing.T) {
	h := newConnectorHarness(t)
	lease, err := For(h.c, h.slot, nil).lease(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	query := ReadQuery{OperationID: "operation", Request: OutputCommand{Handle: "h"}}
	if _, err := h.c.cold(context.Background(), lease, query); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("cold read without an observer")
	}
	h.d.Observe = func(processdomain.Seal) (client.ObservationWorkspace, error) { return nil, errors.New("replaced") }
	stored := &storedDouble{}
	h.d.Journal = stored
	if _, err := NewConnector(h.d).cold(context.Background(), lease, query); failureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
		t.Fatal("absent stored result")
	}
	stored.err = errors.New("disk")
	if f := failureOf(t, func() error { _, err := NewConnector(h.d).cold(context.Background(), lease, query); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
		t.Fatal("unreadable stored result")
	}
	if len(stored.loads) != 2 || stored.loads[0] != (mutation.Identity{Scope: mutation.ScopeConnector, OperationID: "operation", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}) {
		t.Fatal("stored lookup crossed its identity", stored.loads)
	}
	// Any original owner beats cold disk bytes.
	h.stage("operation", staged{}.Attempt(), true)
	if f := failureOf(t, func() error { _, err := NewConnector(h.d).cold(context.Background(), lease, query); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || len(stored.loads) != 2 {
		t.Fatal("cold read passed a retained owner")
	}
}

func TestColdLegacyResultIsPrivateToChatGPT(t *testing.T) {
	h := newConnectorHarness(t)
	result, _, _, _, _ := retainedFixture(nil, nil)
	h.d.Journal = &storedDouble{result: &result}
	h.d.Observe = func(processdomain.Seal) (client.ObservationWorkspace, error) {
		t.Fatal("opened a foreign workspace")
		return nil, nil
	}
	h.slot.connection = "other"
	_, err := For(NewConnector(h.d), h.slot, nil).Read(t.Context(), ReadQuery{OperationID: result.Intent.OperationID, Request: OutputCommand{Handle: result.Observation.Handle}})
	if failureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
		t.Fatal(err)
	}
}
