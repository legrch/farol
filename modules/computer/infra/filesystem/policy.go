package filesystem

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// Policies holds one producer per file policy. Both consume the policy
// captured by the existing application owner. No startup flag, MCP body, cached
// settings value or fallback selects authority.
type Policies struct {
	LegacyRead, RootRead         port.Workspace
	LegacyMutation, RootMutation port.MutableWorkspace
}

// stagedWorkspace is the producer that creates a scratch directory in a stage
// owner's retained descriptor.
type stagedWorkspace interface {
	port.MutableWorkspace
	CreateStagedScratch(context.Context, port.MutationRequest, int, port.Root) (*port.MutationReceipt, error)
}

var (
	_ port.DirectoryInspector    = (*Policies)(nil)
	_ port.Search                = (*Policies)(nil)
	_ port.ScratchBoundWorkspace = (*Policies)(nil)
	_ port.ScratchBoundList      = (*Policies)(nil)
	_ port.ScratchBoundSearch    = (*Policies)(nil)
	_ port.ReadDiagnosticPolicy  = (*Policies)(nil)
	_ stagedWorkspace            = (*Mutable)(nil)
)

// NewPolicyReaders is the read producers of both file policies, without
// mutation.
func NewPolicyReaders(home string) (*Policies, error) {
	legacyRead, err := NewWithFilePolicy(home, authority.LegacyProtectedFiles)
	if err != nil {
		return nil, err
	}
	rootRead, err := NewWithFilePolicy(home, authority.RootScopedFiles)
	if err != nil {
		return nil, err
	}
	return &Policies{LegacyRead: legacyRead, RootRead: rootRead}, nil
}

// NewPolicies is both producers of both file policies; mutation refuses the
// running image and the protected roots.
func NewPolicies(home string, protected ...port.Root) (*Policies, error) {
	image, err := ImageRoot()
	if err != nil {
		return nil, err
	}
	return NewPoliciesWithImage(home, image, protected...)
}

// NewPoliciesWithImage is NewPolicies over a selected image root.
func NewPoliciesWithImage(home string, image port.Root, protected ...port.Root) (*Policies, error) {
	protected = append([]port.Root{image}, protected...)
	readers, err := NewPolicyReaders(home)
	if err != nil {
		return nil, err
	}
	legacyMutation, err := NewMutableWithFilePolicy(home, authority.LegacyProtectedFiles, protected...)
	if err != nil {
		return nil, err
	}
	rootMutation, err := NewMutableWithFilePolicy(home, authority.RootScopedFiles, protected...)
	if err != nil {
		return nil, err
	}
	readers.LegacyMutation, readers.RootMutation = legacyMutation, rootMutation
	return readers, nil
}

// MutateScratch never falls back to a generic producer that might ignore the
// original directory identity. File policy remains selected by current owner.
func (o *Policies) MutateScratch(ctx context.Context, request port.MutationRequest, binding mutation.ScratchCleanupBinding) (*port.MutationReceipt, error) {
	policy := request.Workspace.FilePolicy
	if o == nil || !policy.Valid() {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	selected := o.LegacyMutation
	if policy == authority.RootScopedFiles {
		selected = o.RootMutation
	}
	bound, ok := selected.(port.ScratchBoundMutableWorkspace)
	if !ok || bound == nil {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	return bound.MutateScratch(ctx, request, binding)
}

func (o *Policies) BindReadDiagnostic(request port.ReadRequest, value []byte) (string, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return "", err
	}
	policy, ok := selected.(port.ReadDiagnosticPolicy)
	if !ok {
		return "", authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	return policy.BindReadDiagnostic(request, value)
}

func (o *Policies) reader(policy authority.FilePolicy) (port.Workspace, error) {
	if o == nil || !policy.Valid() {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	selected := o.LegacyRead
	if policy == authority.RootScopedFiles {
		selected = o.RootRead
	}
	if selected == nil {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	return selected, nil
}

func (o *Policies) Read(ctx context.Context, request port.ReadRequest) (*port.ReadResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.Read(ctx, request)
}

func (o *Policies) AuthorizeReadDiagnostic(ctx context.Context, request port.ReadRequest) error {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return err
	}
	policy, ok := selected.(port.ReadDiagnosticPolicy)
	if !ok || policy == nil {
		return authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	return policy.AuthorizeReadDiagnostic(ctx, request)
}

// Diagnostic reads use the same selected policy owner as ordinary reads and
// never fall back to an adapter that cannot bind the original file handles.
func (o *Policies) ReadScratch(ctx context.Context, request port.ReadRequest, binding port.ScratchReadBinding) (*port.ReadResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	bound, ok := selected.(port.ScratchBoundWorkspace)
	if !ok || bound == nil {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	return bound.ReadScratch(ctx, request, binding)
}

func (o *Policies) ListScratch(ctx context.Context, request port.ListRequest, binding port.ScratchReadBinding) (*port.ListResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	bound, ok := selected.(port.ScratchBoundList)
	if !ok || bound == nil {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	return bound.ListScratch(ctx, request, binding)
}

func (o *Policies) SearchScratch(ctx context.Context, request port.SearchRequest, binding port.ScratchReadBinding) (*port.SearchResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	bound, ok := selected.(port.ScratchBoundSearch)
	if !ok || bound == nil {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	return bound.SearchScratch(ctx, request, binding)
}

func (o *Policies) List(ctx context.Context, request port.ListRequest) (*port.ListResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.List(ctx, request)
}

func (o *Policies) Inspect(ctx context.Context, request port.ListRequest) (*port.DirectoryBinding, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	inspector, ok := selected.(port.DirectoryInspector)
	if !ok {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	return inspector.Inspect(ctx, request)
}

func (o *Policies) Search(ctx context.Context, request port.SearchRequest) (*port.SearchResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	search, ok := selected.(port.Search)
	if !ok {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	return search.Search(ctx, request)
}

func (o *Policies) Mutate(ctx context.Context, request port.MutationRequest) (*port.MutationReceipt, error) {
	policy := request.Workspace.FilePolicy
	if o == nil || !policy.Valid() {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	selected := o.LegacyMutation
	if policy == authority.RootScopedFiles {
		selected = o.RootMutation
	}
	if selected == nil {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	return selected.Mutate(ctx, request)
}

// CreateStagedScratch selects the same qualified file-policy owner as Mutate.
// The borrowed staging descriptor remains owned by the original stage lease.
func (o *Policies) CreateStagedScratch(ctx context.Context, request port.MutationRequest, fd int, root port.Root) (*port.MutationReceipt, error) {
	policy := request.Workspace.FilePolicy
	if o == nil || !policy.Valid() {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	selected := o.LegacyMutation
	if policy == authority.RootScopedFiles {
		selected = o.RootMutation
	}
	staged, ok := selected.(stagedWorkspace)
	if !ok || staged == nil {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	return staged.CreateStagedScratch(ctx, request, fd, root)
}

// RemoveEmptyScratch uses the original workspace file-policy owner. The
// caller still owns journal admission and the whole-run exclusion fence.
func (o *Policies) RemoveEmptyScratch(ctx context.Context, request port.ScratchCleanupRequest) error {
	policy := request.Workspace.FilePolicy
	if o == nil || !policy.Valid() {
		return authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	selected := o.LegacyMutation
	if policy == authority.RootScopedFiles {
		selected = o.RootMutation
	}
	cleanup, ok := selected.(port.ScratchCleanupWorkspace)
	if !ok || cleanup == nil {
		return authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	return cleanup.RemoveEmptyScratch(ctx, request)
}

// File cleanup stays on the same selected policy producer as file mutation.
func (o *Policies) RemoveScratchFile(ctx context.Context, request port.ScratchFileCleanupRequest) error {
	policy := request.Workspace.FilePolicy
	if o == nil || !policy.Valid() {
		return authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	selected := o.LegacyMutation
	if policy == authority.RootScopedFiles {
		selected = o.RootMutation
	}
	cleanup, ok := selected.(port.ScratchFileCleanupWorkspace)
	if !ok || cleanup == nil {
		return authority.Fail("WORKSPACE_INVALID_REQUEST", "file-policy")
	}
	return cleanup.RemoveScratchFile(ctx, request)
}
