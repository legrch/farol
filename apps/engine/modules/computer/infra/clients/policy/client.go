package policy

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
)

// Client holds one producer per file policy. Both consume the policy
// captured by the existing application owner. No startup flag, MCP body, cached
// settings value or fallback selects authority.
type Client struct {
	LegacyRead     clientport.Files
	RootRead       clientport.Files
	LegacyMutation clientport.MutableWorkspace
	RootMutation   clientport.MutableWorkspace
}

var (
	_ clientport.Files            = (*Client)(nil)
	_ clientport.MutableWorkspace = (*Client)(nil)
)

// NewReaders supplies both policies without mutation.
func NewReaders(home string) (*Client, error) {
	legacyRead, rootRead, err := filesystemclient.NewReaders(home)
	if err != nil {
		return nil, err
	}
	return &Client{
		LegacyRead: legacyRead,
		RootRead:   rootRead,
	}, nil
}

// New is both producers of both file policies; mutation refuses the
// running image and the protected roots.
func New(home string, protected ...workspace.Root) (*Client, error) {
	image, err := filesystemclient.ImageRoot()
	if err != nil {
		return nil, err
	}
	return NewWithImage(home, image, protected...)
}

// NewWithImage is New over a selected image root.
func NewWithImage(home string, image workspace.Root, protected ...workspace.Root) (*Client, error) {
	protected = append([]workspace.Root{image}, protected...)
	readers, err := NewReaders(home)
	if err != nil {
		return nil, err
	}
	legacyMutation, err := filesystemclient.NewMutableWithFilePolicy(home, authority.LegacyProtectedFiles, protected...)
	if err != nil {
		return nil, err
	}
	rootMutation, err := filesystemclient.NewMutableWithFilePolicy(home, authority.RootScopedFiles, protected...)
	if err != nil {
		return nil, err
	}
	readers.LegacyMutation, readers.RootMutation = legacyMutation, rootMutation
	return readers, nil
}

func (o *Client) reader(policy authority.FilePolicy) (clientport.Files, error) {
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
func (o *Client) writer(policy authority.FilePolicy) (clientport.MutableWorkspace, error) {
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
