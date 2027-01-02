// Package browse reads approved folders under a lease: bounded listing
// and inspection under current owner approval.
package browse

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Deps are the publication the folder commands read under and the parts
// of the root a read needs.
type Deps struct {
	Publication capabilityport.FolderPublication
	// Native is the workspace on the disk, nil where the root has none. It and
	// Clock are asked at each call: the routes are composed once, and each of
	// their calls reads what the root holds then.
	Native clientport.FoldersSource
	Clock  clientport.RootClock
}

// Capability reads approved folders: for the folder commands under the approval
// published at the asked generation, for the desktop's listing under the lease
// its caller brings. It creates no Chat or Task admission.
type Capability struct {
	d Deps
}

var (
	_ capabilityport.FolderBrowser    = (*Capability)(nil)
	_ capabilityport.DirectoryBrowser = (*Capability)(nil)
)

// New returns the reading over d.
func New(d Deps) *Capability {
	return &Capability{d: d}
}

// reading is what one call reads with: its lease, the workspace on the disk and
// the clock. CurrentOwnerApproval owns synchronization; its callback is
// synchronous and cannot escape to another goroutine.
type reading struct {
	current capabilityport.CurrentOwnerApproval
	native  clientport.Folders
	clock   clock.Clock
}

func (c *Capability) under(lease capabilityport.CurrentOwnerApproval, native clientport.Folders) *reading {
	return &reading{
		current: lease,
		native:  native,
		clock:   c.d.Clock.CurrentClock(),
	}
}

// directoryQuery names one approved directory.
type directoryQuery struct {
	WorkspaceID  string
	RelativePath string
}

// open renews the owner approval and reads under the publication in force at the
// generation.
func (c *Capability) open(ctx context.Context, scope capabilityport.FolderScope) (*reading, error) {
	if c.d.Publication == nil || !c.Ready() || c.d.Clock == nil {
		return nil, &domain.FolderFailure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"}
	}
	native := c.d.Native.NativeFolders()
	// The look comes first: no renewal is spent on a generation nobody
	// published.
	found, err := c.d.Publication.Acknowledged(ctx, scope.Generation)
	if err != nil {
		return nil, lower(folder.Unpublished(err))
	}
	if err = c.d.Publication.Refresh(ctx); err != nil {
		return nil, lower(folder.Unpublished(err))
	}
	lease, err := c.d.Publication.Lease(ctx, found)
	if err != nil {
		return nil, lower(folder.Unpublished(err))
	}
	return c.under(lease, native), nil
}

// lower keeps the code of a refusal; anything else leaves the read unknown.
func lower(err error) error {
	var refusal *domain.FolderFailure
	if errors.As(err, &refusal) {
		return &domain.FolderFailure{
			Code:    refusal.Code,
			Unknown: refusal.Unknown,
		}
	}
	return &domain.FolderFailure{
		Code:    folder.CodeReadFailed,
		Unknown: true,
	}
}

// unread is a failure of the reading: its code where it may be disclosed, and an
// exclusion named as one.
func unread(err error) error {
	code, _, excluded := browse.Disclosed(err)
	if excluded {
		return &domain.FolderFailure{Code: folder.CodePathExcluded}
	}
	return &domain.FolderFailure{Code: code}
}

// crossed is a reply that does not answer the asked read.
var crossed = &domain.FolderFailure{
	Code:    folder.CodeReadFailed,
	Unknown: true,
}

func measured(l *capabilityport.DirectoryRead) workspace.Root {
	return workspace.Root{
		Path:   l.Root,
		Device: l.RootIdentity.Device,
		Inode:  l.RootIdentity.Inode,
	}
}

func asked(scope capabilityport.FolderScope, workspaceID, relativePath string) bool {
	return workspaceID == scope.WorkspaceID && relativePath == scope.RelativePath
}

// directory dispatches exactly one native listing between two current-approval
// reads; an inspection of a workspace root asks once more before it reads Git.
// The fixed lease gates dispatch and disclosure through the injected clock. It
// does not create an ambient timer or promise to interrupt blocked native IO;
// native execution retains the caller's cancellation context. With inspectOnly it
// checks the directory and returns its physical access, without collecting child
// entries. It changes no state.
func (s *reading) directory(ctx context.Context, q directoryQuery, inspectOnly bool) (*capabilityport.DirectoryRead, error) {
	if s == nil || s.current == nil || s.native == nil || s.clock == nil {
		return nil, browse.Unavailable()
	}
	if err := active(ctx, s.clock.Now()); err != nil {
		return nil, err
	}
	if !authority.OwnerIdentifier(q.WorkspaceID, 120) || !browse.Relative(q.RelativePath) {
		return nil, authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	var initial authority.Approval
	var descriptor clientport.Descriptor
	var target string
	var deadline time.Time
	var historyApproved bool
	err := s.withCurrent(ctx, func(a authority.Approval) error {
		now := s.clock.Now()
		if err := active(ctx, now); err != nil {
			return err
		}
		w, found := authority.FindApproved(a, q.WorkspaceID)
		if !found {
			return authority.Fail("AUTHORITY_PATH_DENIED", "computer-approval")
		}
		target = browse.Join(w.Root, q.RelativePath)
		if err := authority.AuthorizeOwnerList(a, q.WorkspaceID, target, now); err != nil {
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
		descriptor = clientport.Descriptor{
			FilePolicy:  a.FilePolicy,
			WorkspaceID: w.WorkspaceID,
			Root:        w.Root,
			ApprovedRoot: workspace.Root{
				Path:   w.Root,
				Device: w.RootIdentity.Device,
				Inode:  w.RootIdentity.Inode,
			},
		}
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
	nativeRequest := clientport.ListParams{
		Workspace:    descriptor,
		RelativePath: q.RelativePath,
	}
	nativeRequest.Workspace.DeniedPaths = slices.Clone(descriptor.DeniedPaths)
	var checked *clientport.ListResult
	if inspectOnly {
		binding, failure := s.native.Inspect(ctx, nativeRequest)
		err = failure
		checked = &clientport.ListResult{Binding: binding}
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
	if binding.RelativePath != q.RelativePath || binding.Root != descriptor.Root || binding.ApprovedRoot != descriptor.ApprovedRoot {
		return nil, authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace")
	}
	root := witnessedRoot(binding)
	var metadata *authority.GitMetadata
	if inspectOnly && q.RelativePath == "." {
		// The Git layout is a second read, so it is admitted like the first.
		if err = s.stillAdmitted(ctx, initial, q.WorkspaceID, target, deadline, nil); err != nil {
			return nil, err
		}
		if metadata, err = s.discover(ctx, root, historyApproved); err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry, "/")
		if len(entry) > 1024 || !browse.Relative(name) || name == "." || strings.Contains(name, "/") || seen[name] {
			return nil, malformed()
		}
		seen[name] = true
		if err := authority.AuthorizeOwnerList(initial, q.WorkspaceID, target+"/"+name, s.clock.Now()); err != nil {
			return nil, err
		}
	}
	var result *capabilityport.DirectoryRead
	err = s.stillAdmitted(ctx, initial, q.WorkspaceID, target, deadline, func() {
		result = &capabilityport.DirectoryRead{
			WorkspaceID:  q.WorkspaceID,
			RelativePath: q.RelativePath,
			Root:         root.Path,
			RootIdentity: authority.RootIdentity{
				Device: root.Device,
				Inode:  root.Inode,
			},
			WritableByOthers: binding.WritableByOthers,
			Entries:          slices.Clone(entries),
			Truncated:        truncated,
			GitMetadata:      metadata,
		}
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// stillAdmitted asks the lease and the current approval again, running admitted
// while that approval is held.
func (s *reading) stillAdmitted(ctx context.Context, initial authority.Approval, workspaceID, target string, deadline time.Time, admitted func()) error {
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
func (s *reading) discover(ctx context.Context, root workspace.Root, historyApproved bool) (*authority.GitMetadata, error) {
	found, err := s.native.GitMetadata(ctx, clientport.GitMetadataParams{
		Measured:        root,
		HistoryApproved: historyApproved,
	})
	var refused *domain.AuthorityFailure
	if errors.As(err, &refused) && refused.Code != "WORKSPACE_ROOT_CHANGED" && ctx.Err() == nil {
		return nil, nil
	}
	return found, err
}

// witnessedRoot reports the approved root's path with the identity this
// operation measured natively (path-bound approval: the saved pair is only
// the approval record). A native result without a witness keeps the record.
func witnessedRoot(binding clientport.DirectoryBinding) workspace.Root {
	if binding.ApprovedPhysical.Device == "" || binding.ApprovedPhysical.Inode == "" {
		return binding.ApprovedRoot
	}
	return workspace.Root{
		Path:   binding.ApprovedRoot.Path,
		Device: binding.ApprovedPhysical.Device,
		Inode:  binding.ApprovedPhysical.Inode,
	}
}

// Preserve callback failures even if a broken port swallows them. A skipped,
// repeated, late or mutated callback snapshot cannot admit or disclose output.
func (s *reading) withCurrent(ctx context.Context, inspect func(authority.Approval) error) error {
	calls := 0
	closed := false
	var callbackErr error
	var original *authority.Approval
	var captured authority.Approval
	err := s.current.WithCurrent(ctx, func(a *authority.Approval) error {
		if closed {
			return browse.Unavailable()
		}
		calls++
		if calls != 1 {
			callbackErr = browse.Unavailable()
			return callbackErr
		}
		if a == nil {
			callbackErr = authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-approval")
			return callbackErr
		}
		original, captured = a, a.Clone()
		callbackErr = inspect(captured.Clone())
		return callbackErr
	})
	closed = true
	if calls > 1 || calls == 0 && err == nil {
		return browse.Unavailable()
	}
	if callbackErr != nil {
		return callbackErr
	}
	if calls == 1 && (original == nil || !authority.SameApprovalPolicy(*original, captured) || !original.ExpiresAt.Equal(captured.ExpiresAt)) {
		return browse.Unavailable()
	}
	if err != nil {
		return browse.CurrentFailure(err)
	}
	return nil
}

func malformed() error {
	return authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
}

func active(ctx context.Context, now time.Time) error {
	if ctx == nil || ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	if d, ok := ctx.Deadline(); ok && !now.Before(d) {
		return authority.Fail("AUTHORITY_EXPIRED", "computer-approval")
	}
	return nil
}

func liveLease(ctx context.Context, now, deadline time.Time) error {
	if err := active(ctx, now); err != nil {
		return err
	}
	if now.UnixMilli() <= 0 || now.UnixMilli() > 9007199254740991 || !now.Before(deadline) {
		return authority.Fail("AUTHORITY_EXPIRED", "computer-approval")
	}
	return nil
}
