// Package filesystem implements descriptor-bound Computer workspace reads.
// Native authority is rechecked here independently of application admission.
package filesystem

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/scan"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
)

const maxReadBytes = 256 * 1024

// Client owns no mutable authority or shared request state.
type Client struct {
	homeDirectory string
	filePolicy    authority.FilePolicy
	afterRead     func() // Package-private deterministic fault point; never configured by a caller.
	beforeTarget  func() // Package-private fault point before a read opens its target.
	searches      *scan.Gate
}

// New requires the trusted host home; it is never selected by a tool request.
func New(homeDirectory string) *Client {
	return &Client{homeDirectory: homeDirectory}
}

// NewWithFilePolicy is selected by trusted composition after the owner accepts
// the policy meaning. A tool request cannot choose this constructor. RootScoped
// removes built-in filename bans, not descriptor authority, explicit restrictions,
// no-follow/physical-root checks, byte limits, or compare-and-swap protection.
func NewWithFilePolicy(homeDirectory string, selected authority.FilePolicy) (*Client, error) {
	if !selected.Valid() {
		return nil, walk.Refusal("WORKSPACE_INVALID_REQUEST")
	}
	if _, err := walk.Components(homeDirectory, true, false); err != nil {
		return nil, err
	}
	return &Client{
		homeDirectory: homeDirectory,
		filePolicy:    selected,
	}, nil
}

func (w *Client) parsePolicy(d clientport.Descriptor) (policy.Policy, error) {
	if w == nil {
		return policy.Policy{Exact: d.ExactFilePaths}, walk.Refusal("WORKSPACE_INVALID_REQUEST")
	}
	return policy.Parse(w.homeDirectory, w.filePolicy, d)
}
