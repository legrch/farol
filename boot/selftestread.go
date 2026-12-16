package boot

import (
	"context"
	"strconv"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/transport/desktop"
)

// The adapter is private to one admitted read; it cannot be selected by a
// renderer or used to read a different file through the retained descriptors.
type selfTestReadWorkspace struct {
	native    port.ScratchBoundWorkspace
	workspace string
	binding   port.ScratchReadBinding
}

func (w *selfTestReadWorkspace) Read(ctx context.Context, request port.ReadRequest) (*port.ReadResponse, error) {
	if w == nil || w.native == nil || request.Workspace.WorkspaceID != w.workspace || request.RelativePath != state.ScratchPath(w.binding.RunID)+"/check.txt" || request.Range != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return w.native.ReadScratch(ctx, request, w.binding)
}

func (*selfTestReadWorkspace) List(context.Context, port.ListRequest) (*port.ListResponse, error) {
	return nil, workspacect.StoreUnavailable()
}

// readFixture borrows custody only while the run fence is held. Ordinary Read
// admission and final disclosure remain with the selected connector lease.
func (s *SettingsMutationIngress) readFixture(ctx context.Context, r *selfTestRunLease, connector *computerConnector, slot *connectorSlot, call string) (*workspacect.ReadResponse, error) {
	if s == nil || r == nil || ctx == nil || ctx.Err() != nil || connector == nil || connector.mutations != s || slot == nil || slot.Attachment().route == nil || !desktop.ValidID(call) {
		return nil, workspacect.StoreUnavailable()
	}
	native, ok := slot.Attachment().route.workspace.(port.ScratchBoundWorkspace)
	if !ok || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	read, err := s.selftest.BeginRead(ctx, selftestsvc.BeginReadCommand{Run: r, EditHash: selfTestFileHash(selfTestFileAfter)})
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	defer read.End()
	bounded, binding := read.Context(), read.Binding
	execution := slot.Execution()
	if err := connector.checkMutationSlot(bounded, slot, execution); err != nil {
		return nil, err
	}
	e := slot.Execution()
	epoch, err := strconv.ParseUint(e.TaskEpoch, 10, 64)
	if err != nil || strconv.FormatUint(epoch, 10) != e.TaskEpoch {
		return nil, workspacect.StoreUnavailable()
	}
	generation, err := strconv.ParseUint(e.Generation, 10, 64)
	if err != nil || strconv.FormatUint(generation, 10) != e.Generation {
		return nil, workspacect.StoreUnavailable()
	}
	route := *slot.Attachment().route
	route.workspace = &selfTestReadWorkspace{native: native, workspace: r.Workspace(), binding: binding}
	contract, err := route.selectContract(bounded, operationBinding(e.OwnerID, e.SessionID, e.TaskID, epoch, e.ParticipantID, e.TurnID), authority.Read)
	if err != nil {
		return nil, err
	}
	return contract.Read(bounded, workspacect.ReadRequest{OwnerID: e.OwnerID, SessionID: e.SessionID, TaskID: e.TaskID, TaskEpoch: epoch, ParticipantID: e.ParticipantID, TurnID: e.TurnID, Generation: generation, CallID: call, WorkspaceID: r.Workspace(), RelativePath: state.ScratchPath(r.Operation()) + "/check.txt"})
}
