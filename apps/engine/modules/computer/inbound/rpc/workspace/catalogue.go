package workspace

import (
	"context"
	"strconv"

	"github.com/legrch/netgex/rpc"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	desktopenvelope "github.com/legrch/farol/pkg/envelope"
)

var cataloguing = operation[wire.ComputerCatalogueRequest, *computerv1.CatalogueResponse]{
	name:     "Catalogue",
	invalid:  "invalid_catalogue_request",
	departed: "transport",
	envelope: correlated,
	refusal: func(request *wire.ComputerCatalogueRequest, decided *domain.WorkspaceFailure) any {
		return wire.ComputerCatalogueRefusal{
			Request: request,
			Code:    decided.Code,
			Source:  decided.Source,
			Retry:   "never",
		}
	},
	result: catalogueResult,
}

// Catalogue is the desktop method of the opened catalogue.
func Catalogue(opened map[string]rpc.Method) func(Calls, wire.Context) desktopenvelope.Method {
	return serve(opened, "computer.workspace.catalogue", cataloguing)
}

// Catalogue names the workspaces under the lease of this operation.
func (*Server) Catalogue(ctx context.Context, in *computerv1.CatalogueRequest) (*computerv1.CatalogueResponse, error) {
	call, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	out, err := call.service.ListWorkspaces(ctx, workspacesvc.ListWorkspacesQuery{Expected: bindingOf(in)})
	if err != nil {
		return nil, call.answer(err, workspace.Disclosed)
	}
	if len(out.Workspaces) > 32 || !written(out.Consistency, out.Next) {
		return nil, errInvalid
	}
	entries := make([]*computerv1.CatalogueEntry, 0, len(out.Workspaces))
	for _, entry := range out.Workspaces {
		if entry.Refusal.Refused() {
			entry.Refusal = publishedRefusal(entry.Refusal)
		}
		mapped, err := catalogueEntry(entry)
		if err != nil {
			return nil, err
		}
		entries = append(entries, mapped)
	}
	return &computerv1.CatalogueResponse{
		OwnerId:       in.GetOwnerId(),
		SessionId:     in.GetSessionId(),
		TaskId:        in.GetTaskId(),
		TaskEpoch:     in.GetTaskEpoch(),
		ParticipantId: in.GetParticipantId(),
		TurnId:        in.GetTurnId(),
		Generation:    in.GetGeneration(),
		CallId:        in.GetCallId(),
		Workspaces:    entries,
		Consistency:   out.Consistency,
		Next:          out.Next,
	}, nil
}

// publishedRefusal is the refusal as the module boundary admits it.
func publishedRefusal(in workspacesvc.CatalogueRefusal) workspacesvc.CatalogueRefusal {
	out := workspace.DisclosedRefusal(in.Code, in.Source, in.Stage, in.Reason)
	return workspacesvc.CatalogueRefusal{
		Code:   out.Code,
		Source: out.Source,
		Stage:  out.Stage,
		Reason: out.Reason,
	}
}

func catalogueEntry(entry workspacesvc.CatalogueEntry) (*computerv1.CatalogueEntry, error) {
	mapped := &computerv1.CatalogueEntry{WorkspaceId: entry.WorkspaceID}
	// A refused entry has no verified root, and none is published.
	if refusal := entry.Refusal; refusal.Refused() {
		if entry.WritableByOthers || !written(entry.WorkspaceID, refusal.Code, refusal.Source, refusal.Stage, refusal.Reason) {
			return nil, errInvalid
		}
		mapped.Refusal = &computerv1.CatalogueEntryRefusal{
			Code:   refusal.Code,
			Source: refusal.Source,
		}
		if refusal.Stage != "" {
			mapped.Refusal.Stage = &refusal.Stage
		}
		if refusal.Reason != "" {
			mapped.Refusal.Reason = &refusal.Reason
		}
		return mapped, nil
	}
	root, err := approvedRoot(entry.ApprovedRoot)
	if err != nil || !written(entry.WorkspaceID, entry.Root) {
		return nil, errInvalid
	}
	mapped.Root, mapped.ApprovedRoot = &entry.Root, root
	// Absent means "no warning": the flag is given only when it is true.
	if entry.WritableByOthers {
		mapped.WritableByOthers = &entry.WritableByOthers
	}
	return mapped, nil
}

// approvedRoot is root with its device and inode as numbers. A spelling the wire
// does not know is no root.
func approvedRoot(root workspace.Root) (*computerv1.ApprovedRoot, error) {
	device, deviceErr := strconv.ParseUint(root.Device, 10, 64)
	inode, inodeErr := strconv.ParseUint(root.Inode, 10, 64)
	if deviceErr != nil || inodeErr != nil || desktopenvelope.Decimal(device) != root.Device || desktopenvelope.Decimal(inode) != root.Inode || !written(root.Path) {
		return nil, errInvalid
	}
	return &computerv1.ApprovedRoot{
		Path:   root.Path,
		Device: device,
		Inode:  inode,
	}, nil
}

func catalogueResult(out *computerv1.CatalogueResponse) (any, error) {
	entries := make([]wire.ComputerCatalogueEntry, 0, len(out.GetWorkspaces()))
	for _, entry := range out.GetWorkspaces() {
		shown := wire.ComputerCatalogueEntry{
			WorkspaceId:      entry.GetWorkspaceId(),
			Root:             entry.Root,
			WritableByOthers: entry.WritableByOthers,
		}
		if entry.GetApprovedRoot() != nil {
			root := rootResult(entry.GetApprovedRoot())
			shown.ApprovedRoot = &root
		}
		if refusal := entry.GetRefusal(); refusal != nil {
			shown.Refusal = &wire.ComputerCatalogueEntryRefusal{
				Code:   refusal.GetCode(),
				Source: refusal.GetSource(),
				Stage:  refusal.Stage,
				Reason: refusal.Reason,
			}
		}
		// The schema of the whole answer does not look into this list.
		if desktopenvelope.ValidateValue("ComputerCatalogueEntry", shown) != nil {
			return nil, errInvalid
		}
		entries = append(entries, shown)
	}
	workspaces, err := array(entries)
	if err != nil {
		return nil, err
	}
	return wire.ComputerCatalogueResponse{
		OwnerId:       out.GetOwnerId(),
		SessionId:     out.GetSessionId(),
		TaskId:        out.GetTaskId(),
		TaskEpoch:     desktopenvelope.Decimal(out.GetTaskEpoch()),
		ParticipantId: out.GetParticipantId(),
		TurnId:        out.GetTurnId(),
		Generation:    desktopenvelope.Decimal(out.GetGeneration()),
		CallId:        out.GetCallId(),
		Workspaces:    workspaces,
		Consistency:   out.GetConsistency(),
		Next:          out.GetNext(),
	}, nil
}

func rootResult(root *computerv1.ApprovedRoot) wire.ComputerApprovedRoot {
	return wire.ComputerApprovedRoot{
		Path:   root.GetPath(),
		Device: desktopenvelope.Decimal(root.GetDevice()),
		Inode:  desktopenvelope.Decimal(root.GetInode()),
	}
}

// correlated admits only a request that names itself and its peer as the wire
// does. Anything else says nothing certain, so its outcome is unknown.
func correlated(request desktopenvelope.Request, peer wire.Context) error {
	if request.OperationID != "" || desktopenvelope.ValidateValue("id", request.RequestID) != nil || desktopenvelope.ValidateValue("Context", peer) != nil {
		return errEnvelope
	}
	return nil
}
