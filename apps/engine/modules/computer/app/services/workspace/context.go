package workspace

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Context uses list authority and checks one selected directory. It is not the
// recursive native list-context verb, a file inventory or an authority grant.
type ContextQuery struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
}
type Root struct{ Path, Device, Inode string }
type ContextResult struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
	Root                              string
	ApprovedRoot                      Root
	Scope                             string
	// Physical is the live root measured for this inspection; internal to
	// the service so one operation's phases stay on one directory.
	Physical Root
	// ApprovedPhysical is the approved ancestor's live identity (internal).
	ApprovedPhysical Root
	// WritableByOthers marks a root that other local users can write to.
	WritableByOthers bool
}

func (s *Service) Context(ctx context.Context, request ContextQuery) (*ContextResult, error) {
	return s.directoryContext(ctx, request, contextOptions{})
}

// InspectQuery selects one directory to check; it changes no state.
type InspectQuery ContextQuery

// InspectResult is the checked directory, in the same shape Context discloses.
type InspectResult ContextResult

// Inspect checks directory access without enumerating children. It retains the
// same execution lease, descriptor binding and disclosure policy as Context.
func (s *Service) Inspect(ctx context.Context, request InspectQuery) (*InspectResult, error) {
	result, err := s.directoryContext(ctx, ContextQuery(request), contextOptions{inspectOnly: true})
	return (*InspectResult)(result), err
}

// contextOptions selects how directoryContext observes the directory and how
// much native failure detail it keeps.
type contextOptions struct{ inspectOnly, keepDiagnostic bool }

// directoryContext keeps native failures coarse unless the caller is the
// catalogue, which discloses a refusal beside usable entries and therefore also
// retains the allowlisted path-free stage/reason pair. The catalogue's final
// discovery disclosure rechecks authority before anything is published.
func (s *Service) directoryContext(ctx context.Context, request ContextQuery, opts contextOptions) (*ContextResult, error) {
	classify := nativeFailure
	if opts.keepDiagnostic {
		classify = nativeReadFailure
	}
	caller := caller{identity: authority.Identity{OwnerID: request.OwnerID, SessionID: request.SessionID, TaskID: request.TaskID, TaskEpoch: request.TaskEpoch}, participantID: request.ParticipantID, workspaceID: request.WorkspaceID, relativePath: request.RelativePath}
	admitted, err := s.admit(ctx, caller, authority.List)
	if err != nil {
		return nil, err
	}
	query := store.ListRequest{Workspace: cloneDescriptor(admitted.descriptor), RelativePath: request.RelativePath}
	var checked *store.ListResponse
	if opts.inspectOnly {
		inspector, ok := s.workspace.(store.DirectoryInspector)
		if !ok {
			return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
		}
		binding, failure := inspector.Inspect(ctx, query)
		err = failure
		checked = &store.ListResponse{Binding: binding}
	} else {
		checked, err = s.workspace.List(ctx, query)
	}
	if err != nil {
		return nil, classify(err)
	}
	if checked == nil || checked.Binding == nil {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	// Metadata copied from policy alone cannot produce a context. The native
	// boundary must return the binding it checked, under this exact descriptor.
	binding := *checked.Binding
	if !validContextBinding(binding) {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	if binding.RelativePath != request.RelativePath || binding.Root != admitted.descriptor.Root || binding.ApprovedRoot != admitted.descriptor.ApprovedRoot {
		return nil, authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace")
	}
	var response *ContextResult
	err = s.disclose(ctx, caller, *admitted, func() {
		response = &ContextResult{OwnerID: request.OwnerID, SessionID: request.SessionID, TaskID: request.TaskID, TaskEpoch: request.TaskEpoch, ParticipantID: request.ParticipantID, TurnID: request.TurnID, Generation: request.Generation, CallID: request.CallID, WorkspaceID: request.WorkspaceID, RelativePath: request.RelativePath,
			Root: binding.Root, ApprovedRoot: Root{Path: binding.ApprovedRoot.Path, Device: binding.ApprovedRoot.Device, Inode: binding.ApprovedRoot.Inode}, Scope: "subtree",
			Physical:         Root{Path: binding.Physical.Path, Device: binding.Physical.Device, Inode: binding.Physical.Inode},
			ApprovedPhysical: Root{Path: binding.ApprovedPhysical.Path, Device: binding.ApprovedPhysical.Device, Inode: binding.ApprovedPhysical.Inode},
			WritableByOthers: binding.WritableByOthers}
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

func validContextBinding(binding store.DirectoryBinding) bool {
	if binding.Root == "/" || binding.ApprovedRoot.Path == "/" || !authority.CanonicalPath(binding.Root) || !authority.CanonicalPath(binding.ApprovedRoot.Path) || !authority.Within(binding.ApprovedRoot.Path, binding.Root) {
		return false
	}
	if _, valid := absoluteTarget(binding.Root, binding.RelativePath); !valid {
		return false
	}
	for _, value := range []string{binding.ApprovedRoot.Device, binding.ApprovedRoot.Inode} {
		if len(value) == 0 || len(value) > 20 {
			return false
		}
		for _, r := range value {
			if r < '0' || r > '9' {
				return false
			}
		}
		if _, err := strconv.ParseUint(value, 10, 64); err != nil {
			return false
		}
	}
	return true
}
