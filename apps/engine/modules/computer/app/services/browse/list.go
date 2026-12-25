package browse

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// ListQuery reads one approved directory; it changes no state.
type ListQuery struct{ WorkspaceID, RelativePath string }
type ListResult struct {
	WorkspaceID, RelativePath string
	Root                      port.Root
	// WritableByOthers marks a root that other local users can write to (D49).
	WritableByOthers bool
	Entries          []string
	Truncated        bool
	// GitMetadata is what a verification of the workspace root approves. Only
	// an inspection of that root reads it.
	GitMetadata *store.GitMetadata
}

// List dispatches exactly one native listing between two current-approval reads;
// an inspection of a workspace root asks once more before it reads Git.
// The fixed lease gates dispatch and disclosure through the injected clock. It
// does not create an ambient timer or promise to interrupt blocked native IO;
// native execution retains the caller's cancellation context.
func (s *Service) List(ctx context.Context, query ListQuery) (*ListResult, error) {
	return s.directory(ctx, query, false)
}

// InspectQuery checks one approved directory; it changes no state.
type InspectQuery ListQuery

// InspectResult is the checked directory; it carries no entries.
type InspectResult ListResult

// Inspect returns physical directory access, without collecting child entries.
func (s *Service) Inspect(ctx context.Context, query InspectQuery) (*InspectResult, error) {
	result, err := s.directory(ctx, ListQuery(query), true)
	return (*InspectResult)(result), err
}

func (s *Service) directory(ctx context.Context, query ListQuery, inspectOnly bool) (*ListResult, error) {
	if s == nil || s.current == nil || s.native == nil || s.clock == nil {
		return nil, unavailable()
	}
	if err := active(ctx, s.clock.Now()); err != nil {
		return nil, err
	}
	if !identifier(query.WorkspaceID) || !relative(query.RelativePath) {
		return nil, authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	var initial authority.Approval
	var descriptor store.Descriptor
	var target string
	var deadline time.Time
	var historyApproved bool
	err := s.withCurrent(ctx, func(a authority.Approval) error {
		now := s.clock.Now()
		if err := active(ctx, now); err != nil {
			return err
		}
		w, found := authority.FindApproved(a, query.WorkspaceID)
		if !found {
			return authority.Fail("AUTHORITY_PATH_DENIED", "computer-approval")
		}
		target = join(w.Root, query.RelativePath)
		if err := authority.AuthorizeOwnerList(a, query.WorkspaceID, target, now); err != nil {
			return err
		}
		initial = a.Clone()
		historyApproved = w.GitHistoryApproved
		deadline = now.Add(authority.OrdinaryExecutionLifetime)
		if a.ExpiresAt.Before(deadline) {
			deadline = a.ExpiresAt
		}
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		descriptor = store.Descriptor{FilePolicy: a.FilePolicy, WorkspaceID: w.WorkspaceID, Root: w.Root,
			ApprovedRoot: port.Root{Path: w.Root, Device: w.RootIdentity.Device, Inode: w.RootIdentity.Inode}}
		for _, e := range a.ExcludedPaths {
			if e.WorkspaceID == w.WorkspaceID && authority.Within(w.Root, e.Path) && e.Path != w.Root {
				descriptor.DeniedPaths = append(descriptor.DeniedPaths, strings.TrimPrefix(e.Path, w.Root+"/"))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := liveLease(ctx, s.clock.Now(), deadline); err != nil {
		return nil, err
	}
	nativeRequest := store.ListRequest{Workspace: descriptor, RelativePath: query.RelativePath}
	nativeRequest.Workspace.DeniedPaths = slices.Clone(descriptor.DeniedPaths)
	var checked *store.ListResponse
	if inspectOnly {
		inspector, ok := s.native.(store.DirectoryInspector)
		if !ok {
			return nil, unavailable()
		}
		binding, failure := inspector.Inspect(ctx, nativeRequest)
		err = failure
		checked = &store.ListResponse{Binding: binding}
	} else {
		checked, err = s.native.List(ctx, nativeRequest)
	}
	if err != nil {
		return nil, err
	}
	if checked == nil || checked.Binding == nil || len(checked.Entries) > 500 {
		return nil, malformed()
	}
	binding := *checked.Binding
	// Keep empty listings representable as a JSON array at the wire boundary.
	entries := append([]string{}, checked.Entries...)
	truncated := checked.Truncated
	if binding.RelativePath != query.RelativePath || binding.Root != descriptor.Root || binding.ApprovedRoot != descriptor.ApprovedRoot {
		return nil, authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace")
	}
	var metadata *store.GitMetadata
	if inspectOnly && query.RelativePath == "." {
		// The Git layout is a second read, so it is admitted like the first.
		if err = s.stillAdmitted(ctx, initial, query.WorkspaceID, target, deadline, nil); err != nil {
			return nil, err
		}
		if metadata, err = s.discover(ctx, witnessedRoot(binding), historyApproved); err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry, "/")
		if len(entry) > 1024 || !relative(name) || name == "." || strings.Contains(name, "/") || seen[name] {
			return nil, malformed()
		}
		seen[name] = true
		if err := authority.AuthorizeOwnerList(initial, query.WorkspaceID, target+"/"+name, s.clock.Now()); err != nil {
			return nil, err
		}
	}
	var result *ListResult
	err = s.stillAdmitted(ctx, initial, query.WorkspaceID, target, deadline, func() {
		result = &ListResult{WorkspaceID: query.WorkspaceID, RelativePath: query.RelativePath,
			Root: witnessedRoot(binding), WritableByOthers: binding.WritableByOthers, Entries: slices.Clone(entries), Truncated: truncated,
			GitMetadata: metadata}
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// stillAdmitted asks the lease and the current approval again, running admitted
// while that approval is held.
func (s *Service) stillAdmitted(ctx context.Context, initial authority.Approval, workspaceID, target string, deadline time.Time, admitted func()) error {
	err := s.withCurrent(ctx, func(current authority.Approval) error {
		now := s.clock.Now()
		if err := liveLease(ctx, now, deadline); err != nil {
			return err
		}
		if !authority.SameApprovalPolicy(initial, current) {
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-approval")
		}
		if err := authority.AuthorizeOwnerList(current, workspaceID, target, now); err != nil {
			return err
		}
		if admitted != nil {
			admitted()
		}
		return nil
	})
	// A successful callback is insufficient: the enclosing port must also succeed.
	if err != nil {
		return err
	}
	return liveLease(ctx, s.clock.Now(), deadline)
}

// discover reads the Git layout of the inspected root. A layout that is not
// followed grants nothing and the folder still passes. A path that no longer
// names the inspected folder publishes nothing.
func (s *Service) discover(ctx context.Context, root port.Root, historyApproved bool) (*store.GitMetadata, error) {
	discoverer, ok := s.native.(store.GitDiscoverer)
	if !ok {
		return nil, unavailable()
	}
	found, err := discoverer.GitMetadata(ctx, root, historyApproved)
	var refused *authority.Failure
	if errors.As(err, &refused) && refused.Code != "WORKSPACE_ROOT_CHANGED" && ctx.Err() == nil {
		return nil, nil
	}
	return found, err
}

// witnessedRoot reports the approved root's path with the identity this
// operation measured natively (path-bound approval: the saved pair is only
// the approval record). A native result without a witness keeps the record.
func witnessedRoot(binding store.DirectoryBinding) port.Root {
	if binding.ApprovedPhysical.Device == "" || binding.ApprovedPhysical.Inode == "" {
		return binding.ApprovedRoot
	}
	return port.Root{Path: binding.ApprovedRoot.Path, Device: binding.ApprovedPhysical.Device, Inode: binding.ApprovedPhysical.Inode}
}
