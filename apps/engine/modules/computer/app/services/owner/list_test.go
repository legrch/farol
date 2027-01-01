package owner

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type inventory struct {
	capability.OwnedCommands
	err error
}

func (i inventory) Owned() ([]process.OwnedCommand, error) {
	rows := make([]process.OwnedCommand, 51)
	rows[50].OperationID = "live"
	rows[50].StartedAt = -1
	return rows, i.err
}

func TestListBoundsAndPropagatesLedgerErrors(t *testing.T) {
	result, err := New(Deps{Commands: inventory{}}).List(t.Context(), ListQuery{})
	if err != nil || !result.More || len(result.Commands) != 50 || result.Commands[0].OperationID != "live" {
		t.Fatal(result, err)
	}
	failure := errors.New("ledger")
	result, err = New(Deps{Commands: inventory{err: failure}}).List(t.Context(), ListQuery{})
	if result != nil || err != failure {
		t.Fatal(result, err)
	}
}
