package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/transport/desktop"
)

// MutateFixture wires the service's fixture file mutation to the
// scratch-bound native workspace, the repository and the connector's
// mutation of operation under call.
func (c Connector) MutateFixture(ctx context.Context, run *selftestsvc.Run, operation, call string, edit bool) (*mutationct.ConnectorResponse, error) {
	owner := c.owner()
	if !owner.rooted() || !c.present() {
		return nil, invalid()
	}
	native, _ := owner.Native.(store.ScratchBoundMutableWorkspace)
	out, err := owner.Service.MutateFile(ctx, selftestsvc.MutateFileCommand{Run: run, OperationID: operation, CallID: call, Edit: edit, Valid: desktop.ValidID, Native: native,
		Owner: owner.Identity,
		Load: func(ctx context.Context, id state.Identity) (*state.State, error) {
			return owner.Repository.Load(ctx, id)
		},
		Invalid: invalid, Unavailable: storeUnavailable,
		Mutate: func(ctx context.Context, operation, call string, request client.SelfTestFileInput, run selftestsvc.FileRun) (any, *client.SelfTestOutcome, error) {
			var command mutationsvc.ConnectorCommand
			mutationct.FillConnectorCommand(&command, c.Bridge.FileRequest(request))
			out, err := mutationct.ConnectorMutate(c.Mutations().Mutate(ctx, mutationsvc.MutateCommand{Slot: c.Slot, OperationID: operation, CallID: call,
				Request: command,
				Run:     &mutationsvc.Run{Workspace: run.Workspace, OperationID: run.OperationID, Owner: run.Owner, Native: run.Native, Generation: run.Generation, Bound: run.Bound, Owns: run.Owns}}))
			return out, c.Bridge.Outcome(out), err
		}})
	if out == nil {
		return nil, err
	}
	response, _ := out.Response.(*mutationct.ConnectorResponse)
	return response, err
}
