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

func (j *journal) FindRecord(context.Context) (*operation.Record, error) {
	record, err := j.answer()
	if !(err == nil) {
		return nil, err
	}
	return &record, err
}

func (j *journal) Recover(_ context.Context, params capabilityport.RecoverLedgerParams) (*capabilityport.LedgerRecovery, error) {
	record, err := j.answer(params.Fresh, params.Partition)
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
