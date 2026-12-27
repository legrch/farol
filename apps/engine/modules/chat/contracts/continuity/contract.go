// Package continuity publishes what Chat keeps of task conversations that
// earlier versions compacted: its recovery once a launch, the removal for a
// task that is gone, and what the recovery concluded of the execution fence.
package continuity

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
)

// owner is what this contract asks of the recovery of one launch.
type owner interface {
	Run(context.Context, app.RunCommand) (*app.RunResult, error)
	Forget(context.Context, app.ForgetCommand) (*app.ForgetResult, error)
	Concluded(app.ConcludedQuery) app.ConcludedResult
}

// Contract is the context of one launch.
type Contract struct{ owner owner }

// New publishes the recovery of one launch.
func New(recovery owner) *Contract { return &Contract{owner: recovery} }

// RecoverRequest names the tasks of the caller. Loaded says that they are all of
// them: the registry was really read.
type RecoverRequest struct {
	Tasks  []string
	Loaded bool
}

// View is what one task shows of its context. An empty Source is none.
type View struct {
	TaskID              string
	Epoch               int64
	Phase, Source, Code string
}

// RecoverResponse is what the tasks now show. Restored: each shows its view, or
// none. A Code: a task that shows a context shows it blocked with that code.
// Neither: nothing changes.
type RecoverResponse struct {
	Restored bool
	Code     string
	Views    []View
}

// Recover runs the recovery, once a launch.
func (c *Contract) Recover(ctx context.Context, request RecoverRequest) (*RecoverResponse, error) {
	ran, err := c.owner.Run(ctx, app.RunCommand{Tasks: request.Tasks, Loaded: request.Loaded})
	if err != nil {
		return nil, err
	}
	response := &RecoverResponse{Restored: ran.Restored, Code: ran.Code}
	for _, shown := range ran.Views {
		response.Views = append(response.Views, View{TaskID: shown.TaskID, Epoch: shown.View.Epoch,
			Phase: string(shown.View.Phase), Source: string(shown.View.Source), Code: shown.View.Code})
	}
	return response, nil
}

type DeleteRequest struct{ TaskID string }

type DeleteResponse struct{}

// Delete removes the context of a task that is gone.
func (c *Contract) Delete(ctx context.Context, request DeleteRequest) (*DeleteResponse, error) {
	if _, err := c.owner.Forget(ctx, app.ForgetCommand{TaskID: request.TaskID}); err != nil {
		return nil, err
	}
	return &DeleteResponse{}, nil
}

type ConclusionRequest struct{}

// ConclusionResponse is what the recovery concluded of the execution fence.
// Without Concluded there is nothing else.
type ConclusionResponse struct {
	Concluded    bool
	Status, Code string
	Held         bool
}

// Conclusion answers without waiting for a recovery under way.
func (c *Contract) Conclusion(_ context.Context, _ ConclusionRequest) (*ConclusionResponse, error) {
	fence := c.owner.Concluded(app.ConcludedQuery{}).Fence
	if fence == nil {
		return &ConclusionResponse{}, nil
	}
	return &ConclusionResponse{Concluded: true, Status: string(fence.Status), Code: fence.Code, Held: fence.Held}, nil
}
