package operation

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

var (
	background = context.Background()
	stored     = operation.Record{
		ID:    "id",
		Phase: operation.Retained,
	}
	refused = errors.New("refused")
)

// journal is the ledger as a test sets its answers: it keeps what it was asked.
type journal struct {
	capabilityport.Ledger
	asked []any
	err   error
}

func over(t *testing.T, held *journal) *Service {
	t.Helper()
	s, err := New(Deps{Ledger: held})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (j *journal) answer(asked ...any) (operation.Record, error) {
	j.asked = asked
	if j.err != nil {
		return operation.Record{}, j.err
	}
	return stored, nil
}

func (j *journal) Acknowledge(_ context.Context, id string) (operation.Record, error) {
	return j.answer(id)
}

func (j *journal) Read(context.Context) (operation.Record, bool, error) {
	record, err := j.answer()
	return record, err == nil, err
}

func (j *journal) Recover(_ context.Context, fresh bool, partition string) (*capabilityport.LedgerRecovery, error) {
	record, err := j.answer(fresh, partition)
	if err != nil {
		return nil, err
	}
	return &capabilityport.LedgerRecovery{
		ObservationUnknown: true,
		Record:             record,
		Outstanding:        true,
	}, nil
}

func TestTheLedgerIsRequired(t *testing.T) {
	if s, err := New(Deps{}); s != nil || !errors.Is(err, errDependencies) {
		t.Fatal(s, err)
	}
}
