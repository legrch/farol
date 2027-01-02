// Package workspace owns read disclosure under current task and Computer
// authority. Native IO and repository lifetimes are supplied by composition.
package workspace

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Deps supplies the clock and the current route for each operation.
type Deps struct {
	Clock clock.Clock
	Route capabilityport.ReadRoutes
}

type Service struct {
	clock clock.Clock
	route capabilityport.ReadRoutes
}

func New(dependencies Deps) *Service {
	return &Service{
		clock: dependencies.Clock,
		route: dependencies.Route,
	}
}

// leased belongs to one operation, including all passes of discovery.
type leased struct {
	workspace clientport.Workspace
	clock     clock.Clock
	access    capabilityport.ExecutionAccessRepository
	selected  authority.Binding
}

// AdmissionError keeps a failed selection of the route, and an unclassified lease
// error, distinct from a file failure. Only the adapter knows the caller's error
// vocabulary.
type AdmissionError struct {
	Cause     error
	Selection bool
}

func (e *AdmissionError) Error() string {
	return e.Cause.Error()
}

func (e *AdmissionError) Unwrap() error { return e.Cause }

func admissionFailure(err error, selection bool) error {
	refusal := workspace.RouteFailure(err)
	var decided *domain.WorkspaceFailure
	if selection || !errors.As(refusal, &decided) || decided == nil {
		return &AdmissionError{
			Cause:     refusal,
			Selection: selection,
		}
	}
	return decided
}

// current asks the owner on every call, even after a refusal.
func (s *Service) current(ctx context.Context) (capabilityport.ReadRoute, error) {
	if err := cancelled(ctx); err != nil {
		return nil, err
	}
	if s == nil || s.route == nil {
		return nil, admissionFailure(workspace.Unavailable(), true)
	}
	route, err := s.route.Selected()
	if err != nil {
		return nil, admissionFailure(err, true)
	}
	if route == nil {
		return nil, admissionFailure(workspace.Unavailable(), true)
	}
	return route, nil
}

func (s *Service) take(ctx context.Context, expected authority.Binding, kind authority.Capability) (leased, error) {
	route, err := s.current(ctx)
	if err != nil {
		return leased{}, err
	}
	access, err := route.Select(ctx, capabilityport.ReadRouteSelectParams{
		Expected: expected,
		Kind:     kind,
	})
	return s.bind(route, access, err)
}

func (s *Service) bind(route capabilityport.ReadRoute, lease capabilityport.ExecutionAccessRepository, err error) (leased, error) {
	if err != nil {
		return leased{}, admissionFailure(err, false)
	}
	if lease == nil || s.clock == nil {
		return leased{}, workspace.Unavailable()
	}
	native := route.Native()
	if native == nil {
		return leased{}, workspace.Unavailable()
	}
	binding := lease.Binding()
	if !mutation.Identifier(binding.OwnerID, 80) || !mutation.Identifier(binding.SessionID, 120) || !mutation.Identifier(binding.TaskID, 120) || !mutation.Identifier(binding.TurnID, 120) || !mutation.Identifier(binding.ParticipantID, 120) {
		return leased{}, workspace.RouteFailure(authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant"))
	}
	return leased{
		clock:     s.clock,
		workspace: native,
		access:    lease,
		selected:  binding,
	}, nil
}

type caller struct {
	identity      authority.Identity
	participantID string
	workspaceID   string
	relativePath  string
}

type admission struct {
	action             authority.Action
	descriptor         clientport.Descriptor
	mode               authority.Mode
	authorityID        string
	computerID         string
	computerGeneration uint64
	grantExclusions    []authority.Exclusion
	approvalExclusions []authority.Exclusion
}

// present checks the transport again after the admission of a discovery call.
func present(ctx context.Context) error {
	if ctx.Err() != nil {
		return &domain.WorkspaceFailure{
			Code:   "WORKSPACE_REQUEST_CANCELLED",
			Source: "transport",
			Retry:  "never",
		}
	}
	return nil
}

func (s leased) caller(workspaceID, relativePath string) caller {
	return caller{
		identity:      s.selected.Identity,
		participantID: s.selected.ParticipantID,
		workspaceID:   workspaceID,
		relativePath:  relativePath,
	}
}

func (s leased) withAuthority(ctx context.Context, caller caller, inspect func(*authority.Participant, *authority.Approval) error) error {
	called := false
	err := s.access.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: caller.participantID,
		Inspect: func(snapshot authority.Snapshot) error {
			if called {
				return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
			}
			called = true
			if err := cancelled(ctx); err != nil {
				return err
			}
			if snapshot.Participant == nil || snapshot.Participant.ParticipantID != caller.participantID {
				return authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store")
			}
			p := *snapshot.Participant
			p.Grant = snapshot.Participant.Grant.Clone()
			if err := authority.AuthorizeIdentity(p, caller.identity); err != nil {
				return err
			}
			if snapshot.Approval == nil {
				return authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-policy")
			}
			a := *snapshot.Approval
			a.Workspaces = slices.Clone(a.Workspaces)
			a.ExcludedPaths = slices.Clone(a.ExcludedPaths)
			a.Capabilities = slices.Clone(a.Capabilities)
			return inspect(&p, &a)
		},
	})
	if err != nil {
		var classified *domain.AuthorityFailure
		if errors.As(err, &classified) {
			return err
		}
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	if !called {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	return nil
}

func descriptor(scope authority.Scope, p authority.Participant, a authority.Approval) (clientport.Descriptor, error) {
	denied, exact, err := authority.Confinement(scope, p, a)
	if err != nil {
		return clientport.Descriptor{}, err
	}
	approved, _ := authority.FindApproved(a, scope.WorkspaceID)
	return clientport.Descriptor{
		FilePolicy:  a.FilePolicy,
		WorkspaceID: scope.WorkspaceID,
		Root:        scope.Root,
		ApprovedRoot: workspace.Root{
			Path:   approved.Root,
			Device: approved.RootIdentity.Device,
			Inode:  approved.RootIdentity.Inode,
		},
		DeniedPaths:    denied,
		ExactFilePaths: exact,
	}, nil
}

func (s leased) admit(ctx context.Context, caller caller, kind authority.Capability) (*admission, error) {
	if err := cancelled(ctx); err != nil {
		return nil, err
	}
	var admitted *admission
	err := s.withAuthority(ctx, caller, func(p *authority.Participant, a *authority.Approval) error {
		scope, found := authority.FindScope(p.Grant, caller.workspaceID)
		if !found {
			return authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")
		}
		target, valid := authority.Target(scope.Root, caller.relativePath)
		if !valid {
			return authority.Fail("COMPUTER_PATH_INVALID", "task-grant")
		}
		action := authority.Action{
			Identity: caller.identity,
			Operation: authority.Operation{
				Kind:        kind,
				WorkspaceID: caller.workspaceID,
				Path:        target,
			},
		}
		if err := authority.AuthorizeComputer(*p, *a, action, s.clock.Now()); err != nil {
			return err
		}
		if kind == authority.List && scope.Mode == authority.Exact {
			return authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")
		}
		d, err := descriptor(scope, *p, *a)
		if err != nil {
			return err
		}
		if err := cancelled(ctx); err != nil {
			return err
		}
		admitted = &admission{
			action:             action,
			descriptor:         d,
			mode:               scope.Mode,
			authorityID:        p.Grant.AuthorityID,
			computerID:         p.Grant.ComputerID,
			computerGeneration: p.Grant.ComputerGeneration,
			grantExclusions:    slices.Clone(p.Grant.ExcludedPaths),
			approvalExclusions: slices.Clone(a.ExcludedPaths),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return admitted, nil
}

func (s leased) disclose(ctx context.Context, caller caller, initial admission, publish func()) error {
	if err := cancelled(ctx); err != nil {
		return err
	}
	return s.withAuthority(ctx, caller, func(p *authority.Participant, a *authority.Approval) error {
		if err := authority.AuthorizeComputer(*p, *a, initial.action, s.clock.Now()); err != nil {
			return err
		}
		scope, found := authority.FindScope(p.Grant, caller.workspaceID)
		if !found {
			return authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")
		}
		current, err := descriptor(scope, *p, *a)
		if err != nil {
			return err
		}
		if current.Root != initial.descriptor.Root || scope.Mode != initial.mode || current.ApprovedRoot != initial.descriptor.ApprovedRoot {
			return authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace")
		}
		if current.FilePolicy != initial.descriptor.FilePolicy || p.Grant.AuthorityID != initial.authorityID || p.Grant.ComputerID != initial.computerID || p.Grant.ComputerGeneration != initial.computerGeneration {
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
		}
		// Re-authorizing just the directory is insufficient for list output: a newly
		// excluded descendant or changed exact-file allowlist can revoke disclosure.
		if !slices.Equal(current.DeniedPaths, initial.descriptor.DeniedPaths) || !slices.Equal(current.ExactFilePaths, initial.descriptor.ExactFilePaths) {
			source := authority.DenialSource(scope.RestrictionSource)
			if !slices.Equal(a.ExcludedPaths, initial.approvalExclusions) {
				source = "computer-policy"
			} else {
				for _, exclusion := range p.Grant.ExcludedPaths {
					if !slices.Contains(initial.grantExclusions, exclusion) {
						source = authority.DenialSource(exclusion.RestrictionSource)
						break
					}
				}
			}
			return authority.Fail("AUTHORITY_PATH_DENIED", source)
		}
		if err := cancelled(ctx); err != nil {
			return err
		}
		publish()
		return nil
	})
}

// read checks admission and disclosure for both Read and Bootstrap.
func (s leased) read(ctx context.Context, q ReadFileQuery) (*ReadFileResult, error) {
	caller := s.caller(q.WorkspaceID, q.RelativePath)
	admitted, err := s.admit(ctx, caller, authority.Read)
	if err != nil {
		return nil, err
	}
	native := clientport.ReadParams{
		Workspace:    cloneDescriptor(admitted.descriptor),
		RelativePath: q.RelativePath,
	}
	if q.Range != nil {
		native.Range = new(*q.Range)
	}
	result, err := s.workspace.Read(ctx, native)
	if err != nil {
		failure := nativeReadFailure(err)
		var classified *domain.AuthorityFailure
		if errors.As(failure, &classified) && classified.Stage != "" {
			// A diagnostic is information about the target. Recheck the same
			// authority used for successful disclosure before returning it.
			var bindingErr error
			if err := s.disclose(ctx, caller, *admitted, func() { classified.DiagnosticBinding, bindingErr = s.readDiagnosticBinding(caller, *admitted) }); err != nil {
				return nil, err
			}
			if bindingErr != nil {
				// The original refusal is still authoritative; without its
				// binding the detailed diagnostic cannot be retained safely.
				classified.Stage, classified.Reason, classified.DiagnosticBinding = "", "", ""
			}
		}
		return nil, failure
	}
	if result == nil {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	var response *ReadFileResult
	err = s.disclose(ctx, caller, *admitted, func() {
		response = &ReadFileResult{
			Text:             result.Text,
			Bytes:            result.Bytes,
			SHA256:           result.SHA256,
			FileSHA256:       result.FileSHA256,
			Physical:         result.Physical,
			ApprovedPhysical: result.ApprovedPhysical,
			Page:             result.Page.Clone(),
		}
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

func cancelled(ctx context.Context) error {
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	return nil
}

func nativeFailure(err error) error {
	var refusal *domain.AuthorityFailure
	if errors.As(err, &refusal) && refusal != nil {
		return authority.Fail(refusal.Code, "native-workspace")
	}
	return authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
}

func cloneDescriptor(d clientport.Descriptor) clientport.Descriptor {
	d.DeniedPaths = slices.Clone(d.DeniedPaths)
	d.ExactFilePaths = slices.Clone(d.ExactFilePaths)
	return d
}

func contractInvalid(code string) error {
	return authority.Fail(code, "contract")
}

func nativeReadFailure(err error) error {
	out := nativeFailure(err).(*domain.AuthorityFailure)
	var classified *domain.AuthorityFailure
	if errors.As(err, &classified) && classified != nil && classified.Code == "WORKSPACE_PATH_REFUSED" && classified.Source == "native-workspace" && authority.SafeWorkspaceReadDiagnostic(classified.Stage, classified.Reason) {
		out.Stage, out.Reason = classified.Stage, classified.Reason
	}
	return out
}

func (s leased) readDiagnosticBinding(c caller, a admission) (string, error) {
	binding, err := s.workspace.BindReadDiagnostic(clientport.BindReadDiagnosticParams{
		Request: clientport.ReadParams{
			Workspace:    cloneDescriptor(a.descriptor),
			RelativePath: c.relativePath,
		},
		Snapshot: clientport.ReadDiagnosticSnapshot{
			WorkspaceID:        c.workspaceID,
			RelativePath:       c.relativePath,
			AuthorityID:        a.authorityID,
			ComputerID:         a.computerID,
			Identity:           c.identity,
			ParticipantID:      c.participantID,
			ComputerGeneration: a.computerGeneration,
			Mode:               a.mode,
			Descriptor:         cloneDescriptor(a.descriptor),
		},
	})
	if err != nil || !digest.Valid(binding) {
		return "", authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	return binding, nil
}

type discoverySeal struct {
	participant authority.Participant
	approval    authority.Approval
}

func (s leased) withDiscovery(ctx context.Context, inspect func(*authority.Participant, *authority.Approval) error) error {
	return s.withAuthority(ctx, s.caller("", ""), func(p *authority.Participant, a *authority.Approval) error {
		now := s.clock.Now()
		if now.After(p.Grant.ExpiresAt) {
			return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
		}
		if a.OwnerID != p.Grant.OwnerID {
			return authority.Fail("AUTHORITY_OWNER_MISMATCH", "computer-policy")
		}
		if a.ComputerID != p.Grant.ComputerID || a.Generation != p.Grant.ComputerGeneration || !p.Grant.FilePolicy.Valid() || !a.FilePolicy.Valid() || p.Grant.FilePolicy != a.FilePolicy {
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
		}
		if now.After(a.ExpiresAt) {
			return authority.Fail("AUTHORITY_EXPIRED", "computer-policy")
		}
		return inspect(p, a)
	})
}

func (s leased) captureDiscovery(ctx context.Context) (discoverySeal, error) {
	var seal discoverySeal
	err := s.withDiscovery(ctx, func(p *authority.Participant, a *authority.Approval) error {
		seal = discoverySeal{
			participant: p.Clone(),
			approval:    a.Clone(),
		}
		return nil
	})
	return seal, err
}

func (s leased) discloseDiscovery(ctx context.Context, seal discoverySeal, publish func()) error {
	return s.withDiscovery(ctx, func(p *authority.Participant, a *authority.Approval) error {
		if !authority.SameParticipantCeiling(*p, seal.participant) {
			return authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
		}
		if !authority.SameApprovalPolicy(*a, seal.approval) {
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
		}
		if err := cancelled(ctx); err != nil {
			return err
		}
		publish()
		return nil
	})
}

// directory is what a checked folder of the lease showed: the native answer
// alone.
type directory struct {
	Root         string
	ApprovedRoot workspace.Root
	Scope        string
	// Physical is the live root measured for this inspection; internal to
	// the service so one operation's phases stay on one directory.
	Physical workspace.Root
	// ApprovedPhysical is the approved ancestor's live identity (internal).
	ApprovedPhysical workspace.Root
	// WritableByOthers marks a root that other local users can write to.
	WritableByOthers bool
}

func (d *directory) valid(relativePath string) bool {
	return d != nil && d.Scope == "subtree" && validContextBinding(clientport.DirectoryBinding{
		RelativePath: relativePath,
		Root:         d.Root,
		ApprovedRoot: workspace.Root{
			Path:   d.ApprovedRoot.Path,
			Device: d.ApprovedRoot.Device,
			Inode:  d.ApprovedRoot.Inode,
		},
	})
}

// directoryContext keeps native failures coarse unless the caller is the
// catalogue, which discloses a refusal beside usable entries and therefore also
// retains the allowlisted path-free stage/reason pair. The catalogue's final
// discovery disclosure rechecks authority before anything is published.
func (s leased) directoryContext(ctx context.Context, workspaceID, relativePath string, keepDiagnostic bool) (*directory, error) {
	classify := nativeFailure
	if keepDiagnostic {
		classify = nativeReadFailure
	}
	caller := s.caller(workspaceID, relativePath)
	admitted, err := s.admit(ctx, caller, authority.List)
	if err != nil {
		return nil, err
	}
	checked, err := s.workspace.Inspect(ctx, clientport.ListParams{
		Workspace:    cloneDescriptor(admitted.descriptor),
		RelativePath: relativePath,
	})
	if err != nil {
		return nil, classify(err)
	}
	if checked == nil {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	// Metadata copied from policy alone cannot produce a context. The native
	// boundary must return the binding it checked, under this exact descriptor.
	binding := *checked
	if !validContextBinding(binding) {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	if binding.RelativePath != relativePath || binding.Root != admitted.descriptor.Root || binding.ApprovedRoot != admitted.descriptor.ApprovedRoot {
		return nil, authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace")
	}
	var response *directory
	err = s.disclose(ctx, caller, *admitted, func() {
		response = &directory{
			Root: binding.Root,
			ApprovedRoot: workspace.Root{
				Path:   binding.ApprovedRoot.Path,
				Device: binding.ApprovedRoot.Device,
				Inode:  binding.ApprovedRoot.Inode,
			},
			Scope: "subtree",
			Physical: workspace.Root{
				Path:   binding.Physical.Path,
				Device: binding.Physical.Device,
				Inode:  binding.Physical.Inode,
			},
			ApprovedPhysical: workspace.Root{
				Path:   binding.ApprovedPhysical.Path,
				Device: binding.ApprovedPhysical.Device,
				Inode:  binding.ApprovedPhysical.Inode,
			},
			WritableByOthers: binding.WritableByOthers,
		}
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

func validContextBinding(binding clientport.DirectoryBinding) bool {
	if binding.Root == "/" || binding.ApprovedRoot.Path == "/" || !authority.CanonicalPath(binding.Root) || !authority.CanonicalPath(binding.ApprovedRoot.Path) || !authority.Within(binding.ApprovedRoot.Path, binding.Root) {
		return false
	}
	if _, valid := authority.Target(binding.Root, binding.RelativePath); !valid {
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

// Fixed binds a connector slot to the route qualified at its opening.
type Fixed struct {
	Route capabilityport.ReadRoute
}

func (f Fixed) Selected() (capabilityport.ReadRoute, error) {
	return f.Route, nil
}
