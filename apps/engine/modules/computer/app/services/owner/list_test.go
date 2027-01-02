package owner

import (
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type inventory struct {
	capabilityport.OwnedCommands
	err error
}

func (i inventory) Owned() ([]process.OwnedCommand, error) {
	rows := make([]process.OwnedCommand, 50)
	for i := range rows {
		rows[i].Client = identity.ChatGPT
	}
	return append(rows, process.OwnedCommand{
		Client:      identity.ClaudeLocal,
		OperationID: "live",
		StartedAt:   -1,
		CanStop:     true,
	}), i.err
}

func TestListBoundsAndPropagatesLedgerErrors(t *testing.T) {
	result, err := New(Deps{Commands: inventory{}}).List(t.Context(), ListQuery{})
	if err != nil || !result.More || len(result.Commands) != 50 || result.Commands[0].OperationID != "live" || result.Commands[0].Client != identity.ClaudeLocal {
		t.Fatal(result, err)
	}
	failure := errors.New("ledger")
	result, err = New(Deps{Commands: inventory{err: failure}}).List(t.Context(), ListQuery{})
	if result != nil || err != failure {
		t.Fatal(result, err)
	}
}
