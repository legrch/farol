package task

import (
	"context"
	"errors"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

var (
	ctx     = context.Background()
	until   = time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	verdict = task.Verdict{
		Code: "code",
		Drop: true,
	}
	refused = errors.New("refused")
	beside  = errors.New("beside")
)

// one is the prepared task as a test sets its answers: it keeps what it was
// asked.
type one struct {
	asked []any
	err   error
}

func over(t *testing.T, held *one) *Service {
	t.Helper()
	s, err := New(Deps{Prepared: held})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (o *one) Recover(context.Context) error {
	o.asked = []any{}
	return o.err
}

func (o *one) Current(_ context.Context, params capabilityport.CurrentParams) (*capabilityport.CurrentResult, error) {
	o.asked = []any{params.Kind, params.Workspace, params.ID, params.Shown, params.Facts.Build}
	if o.err != nil {
		return &capabilityport.CurrentResult{
			Refusal: "",
			Verdict: task.Verdict{},
		}, o.err
	}
	return &capabilityport.CurrentResult{
		Refusal: "refusal",
		Verdict: verdict,
	}, nil
}

func (o *one) Prepare(_ context.Context, params capabilityport.PrepareTaskParams) (*capabilityport.PrepareResult, error) {
	o.asked = []any{params.ID, params.Shown, params.Kind, params.Workspace, params.Facts.Build, params.Paths[0]}
	if o.err != nil {
		return &capabilityport.PrepareResult{
			Until: time.Time{},
			Files: nil,
		}, o.err
	}
	return &capabilityport.PrepareResult{
		Until: until,
		Files: []task.File{{Name: "a"}},
	}, nil
}

func (o *one) Submit(_ context.Context, params capabilityport.SubmitParams) (*capabilityport.PreparedSubmission, error) {
	o.asked = []any{params.ID, params.Facts.Build, params.Saved}
	if o.err != nil {
		return nil, o.err
	}
	return &capabilityport.PreparedSubmission{
		Granted: true,
		Message: "message",
		Files:   []task.File{{Name: "a"}},
		Verdict: verdict,
		Dropped: &capabilityport.PreparedCancellation{
			Removed: true,
			Discard: beside,
		},
	}, nil
}

func (o *one) Finish(_ context.Context, ended capabilityport.PreparedEnd) (*capabilityport.PreparedFinish, error) {
	o.asked = []any{ended}
	if o.err != nil {
		return nil, o.err
	}
	return &capabilityport.PreparedFinish{
		Removed:   true,
		SavedErr:  beside,
		Record:    operation.Record{ID: "id"},
		RecordErr: beside,
	}, nil
}

func (o *one) Cancel(_ context.Context, params capabilityport.CancelParams) (*capabilityport.PreparedCancellation, error) {
	o.asked = []any{params.ID, params.KeepRecord}
	if o.err != nil {
		return nil, o.err
	}
	return &capabilityport.PreparedCancellation{
		Removed: true,
		Discard: beside,
	}, nil
}

func TestThePreparedTaskIsRequired(t *testing.T) {
	if s, err := New(Deps{}); s != nil || !errors.Is(err, errDependencies) {
		t.Fatal(s, err)
	}
}
