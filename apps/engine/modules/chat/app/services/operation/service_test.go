package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

var (
	background = context.Background()
	stored     = operation.Record{ID: "id", Phase: operation.Retained}
	refused    = errors.New("refused")
)

// journal is the ledger as a test sets its answers: it keeps what it was asked.
type journal struct {
	capability.Ledger
	asked   []any
	err     error
	granted bool
}

func over(t *testing.T, held *journal) *Service {
	t.Helper()
	s, err := New(Dependencies{Ledger: held})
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

func (j *journal) Prepare(_ context.Context, id string, kind operation.Kind) (operation.Record, error) {
	return j.answer(id, kind)
}

func (j *journal) Intent(_ context.Context, id string) (operation.Record, bool, error) {
	record, err := j.answer(id)
	return record, j.granted, err
}

func (j *journal) Discard(_ context.Context, id string) (operation.Record, error) {
	return j.answer(id)
}

func (j *journal) Retain(_ context.Context, id string, result operation.Result, beforeDispatch bool) (operation.Record, error) {
	return j.answer(id, result, beforeDispatch)
}

func (j *journal) Acknowledge(_ context.Context, id string) (operation.Record, error) {
	return j.answer(id)
}

func (j *journal) Read(context.Context) (operation.Record, bool, error) {
	record, err := j.answer()
	return record, err == nil, err
}

func (j *journal) Dismiss(context.Context) (operation.Record, string, error) {
	record, err := j.answer()
	return record, record.ID, err
}

func (j *journal) Recover(_ context.Context, fresh bool, partition string) (*capability.LedgerRecovery, error) {
	record, err := j.answer(fresh, partition)
	if err != nil {
		return nil, err
	}
	return &capability.LedgerRecovery{ObservationUnknown: true, Record: record, Outstanding: true}, nil
}

func TestTheLedgerIsRequired(t *testing.T) {
	if s, err := New(Dependencies{}); s != nil || !errors.Is(err, errDependencies) {
		t.Fatal(s, err)
	}
}
