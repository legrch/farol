package filesystem

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Policies holds one producer per file policy. Both consume the policy
// captured by the existing application owner. No startup flag, MCP body, cached
// settings value or fallback selects authority.
type Policies struct {
	LegacyRead, RootRead         store.Files
	LegacyMutation, RootMutation store.MutableWorkspace
}

var (
	_ store.Files            = (*Policies)(nil)
	_ store.MutableWorkspace = (*Policies)(nil)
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
	// One gate for both: an engine builds one set of policies.
	legacyRead.searches = newSearchGate()
	rootRead.searches = legacyRead.searches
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

func (o *Policies) BindReadDiagnostic(request store.ReadRequest, value store.ReadDiagnosticSnapshot) (string, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return "", err
	}
	return selected.BindReadDiagnostic(request, value)
}

func (o *Policies) reader(policy authority.FilePolicy) (store.Files, error) {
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

// writer is the mutation producer of a policy; readers without mutation have none.
func (o *Policies) writer(policy authority.FilePolicy) (store.MutableWorkspace, error) {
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
	return selected, nil
}

func (o *Policies) Read(ctx context.Context, request store.ReadRequest) (*store.ReadResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.Read(ctx, request)
}

func (o *Policies) AuthorizeReadDiagnostic(ctx context.Context, request store.ReadRequest) error {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return err
	}
	return selected.AuthorizeReadDiagnostic(ctx, request)
}

func (o *Policies) List(ctx context.Context, request store.ListRequest) (*store.ListResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.List(ctx, request)
}

func (o *Policies) Inspect(ctx context.Context, request store.ListRequest) (*store.DirectoryBinding, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.Inspect(ctx, request)
}

func (o *Policies) Search(ctx context.Context, request store.SearchRequest) (*store.SearchResponse, error) {
	selected, err := o.reader(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.Search(ctx, request)
}

func (o *Policies) Mutate(ctx context.Context, request store.MutationRequest) (*store.MutationReceipt, error) {
	selected, err := o.writer(request.Workspace.FilePolicy)
	if err != nil {
		return nil, err
	}
	return selected.Mutate(ctx, request)
}
