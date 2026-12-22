package conversation

import (
	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/app/services/selection"
)

// Digester hashes the canonical bytes of one configured policy. Composition
// supplies it.
type Digester interface {
	Digest([]byte) (string, error)
}

// ModelCatalogues reads trusted host configurations over one digester.
type ModelCatalogues struct{ digests Digester }

// NewModelCatalogues returns the reader.
func NewModelCatalogues(digests Digester) ModelCatalogues { return ModelCatalogues{digests: digests} }

// ModelCatalogue is one host's mapped policy and browser profiles, opaque to
// its consumer. Neither is an account grant or a provider observation.
type ModelCatalogue struct {
	digests  Digester
	policy   client.ModelPolicy
	profiles []client.BrowserModelProfile
}

// Read accepts the result of the host adapter's strict mapping, which
// composition passes straight through: a contract imports no adapter.
func (m ModelCatalogues) Read(policy client.ModelPolicy, profiles []client.BrowserModelProfile, err error) (*ModelCatalogue, error) {
	if err != nil {
		return nil, err
	}
	return &ModelCatalogue{digests: m.digests, policy: policy, profiles: profiles}, nil
}

// ModelRequest is the model a host asks for; an absent field takes the
// configured default.
type ModelRequest struct{ Harness, Model, Effort, RequestedMode *string }

// ModelCapture is one resolved selection that retains no input.
type ModelCapture struct {
	Selection  Selection
	Resolution ModelResolution
	Required   RequiredControls
}

// Resolve selects the browser route of one request for one account. Its error
// is the resolver's refusal code.
func (c *ModelCatalogue) Resolve(requested ModelRequest, accountID string) (*ModelCapture, error) {
	if c == nil {
		return nil, selection.ConfigInvalid
	}
	out, err := selection.Resolve(c.digests, c.policy, client.ModelRequest{Harness: requested.Harness, Model: requested.Model, Effort: requested.Effort, RequestedMode: requested.RequestedMode}, c.profiles, accountID)
	if err != nil {
		return nil, err
	}
	r := out.Resolution
	return &ModelCapture{Selection: fromSelection(out.Selection),
		Resolution: ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: fromSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID},
		Required:   RequiredControls{Model: out.Required.Model, Effort: out.Required.Effort, Mode: out.Required.Mode, Connector: out.Required.Connector}}, nil
}
