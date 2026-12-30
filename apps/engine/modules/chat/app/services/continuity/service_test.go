package continuity

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// restorer stands for the continuity over the store.
type restorer struct {
	restored []RestoreCommand
	deleted  []DeleteCommand
	answer   RestoreResult
	err      error
	// during runs inside a restore.
	during func()
}

func (r *restorer) Restore(_ context.Context, cmd RestoreCommand) (*RestoreResult, error) {
	r.restored = append(r.restored, cmd)
	if r.during != nil {
		r.during()
	}
	if r.err != nil {
		return nil, r.err
	}
	answer := r.answer
	return &answer, nil
}

func (r *restorer) Delete(_ context.Context, cmd DeleteCommand) (*DeleteResult, error) {
	r.deleted = append(r.deleted, cmd)
	return &DeleteResult{}, r.err
}

func TestALaunchWithoutAStoreRecoversAndConcludesNothing(t *testing.T) {
	var absent *Service
	_, run := absent.Run(context.Background(), RunCommand{})
	_, forget := absent.Forget(context.Background(), ForgetCommand{TaskID: "task"})
	for _, err := range []error{run, forget} {
		if failure.Of(err) != failure.Unavailable {
			t.Fatal(err)
		}
	}
	if fenceOf(absent) != nil {
		t.Fatal("concluded")
	}
}
