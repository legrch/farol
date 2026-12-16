package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	selftestinfra "github.com/legrch/farol/modules/computer/infra/selftest"
	"github.com/legrch/farol/transport/desktop"
)

const selfTestFileBefore = selftestsvc.FileBefore
const selfTestFileAfter = selftestsvc.FileAfter

func selfTestFileHash(value string) string { return selftestsvc.FileHash(value) }

func validSelfTestFileOperation(op mutationct.Operation) bool {
	switch v := op.(type) {
	case mutationct.Write:
		return v.Content == selfTestFileBefore && v.ExpectedSHA256 == nil
	case mutationct.Edit:
		return v.ExpectedSHA256 == selfTestFileHash(selfTestFileBefore) && len(v.Edits) == 1 && v.Edits[0].OldText == selfTestFileBefore && v.Edits[0].NewText == selfTestFileAfter
	default:
		return false
	}
}

// mutateFixture wires the self-test service's fixture file mutation to the
// scratch-bound native workspace, the repository and the connector's
// mutation of operation under call.
func (s *SettingsMutationIngress) mutateFixture(ctx context.Context, r *selfTestRunLease, connector *computerConnector, slot *connectorSlot, operation, call string, edit bool) (*mutationct.ConnectorResponse, error) {
	if s == nil || s.computer == nil || connector == nil || connector.mutations != s || slot == nil {
		return nil, mutationInvalid()
	}
	native, _ := s.dependencies.native.(port.ScratchBoundMutableWorkspace)
	out, err := s.selftest.MutateFile(ctx, selftestsvc.MutateFileCommand{Run: r, OperationID: operation, CallID: call, Edit: edit, Valid: desktop.ValidID, Native: native,
		Owner: selftestsvc.Owner{OwnerID: s.computer.ownerID, ProfileID: s.computer.peer.ProfileId, ComputerID: s.computer.computerID},
		Load: func(ctx context.Context, id state.Identity) (*state.State, error) {
			return s.dependencies.repository.Load(ctx, id)
		},
		Invalid: mutationInvalid, Unavailable: workspacect.StoreUnavailable,
		Mutate: func(ctx context.Context, operation, call string, request port.SelfTestFileRequest, bound *selftestsvc.BoundWorkspace) (any, *port.SelfTestOutcome, error) {
			out, err := connector.mutateForSelfTest(ctx, slot, operation, call, selftestinfra.FileRequest(request), r, bound)
			return out, selftestinfra.Outcome(out), err
		}})
	if out == nil {
		return nil, err
	}
	response, _ := out.Response.(*mutationct.ConnectorResponse)
	return response, err
}
