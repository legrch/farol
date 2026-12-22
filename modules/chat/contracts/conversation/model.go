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

// ModelPolicy is the configured model policy of one host: its harnesses by name
// and each harness's models by alias.
type ModelPolicy struct {
	DefaultHarness string
	Harnesses      map[string]ModelHarnessPolicy
}

type ModelHarnessPolicy struct {
	DefaultModel string
	Models       map[string]ConfiguredModel
}

type ConfiguredModel struct {
	Model         string
	DefaultEffort *string
}

// BrowserModelProfile is trusted compiled capability metadata of one browser
// route, never an observation of it.
type BrowserModelProfile struct {
	ID, Executor, RuntimeModel, ModelID string
	DefaultEffort, Mode                 string
	Efforts                             []BrowserModelEffort
	Required                            RequiredControls
}

type BrowserModelEffort struct{ Requested, Resolved string }

// ModelCatalogue is one host's mapped policy and browser profiles, opaque to
// its consumer. Neither is an account grant or a provider observation.
type ModelCatalogue struct {
	digests  Digester
	policy   client.ModelPolicy
	profiles []client.BrowserModelProfile
}

// Read accepts the result of the host adapter's strict mapping, which
// composition passes straight through: a contract imports no adapter. The
// catalogue keeps its own copy of both values.
func (m ModelCatalogues) Read(policy ModelPolicy, profiles []BrowserModelProfile, err error) (*ModelCatalogue, error) {
	if err != nil {
		return nil, err
	}
	return &ModelCatalogue{digests: m.digests, policy: toPolicy(policy), profiles: toProfiles(profiles)}, nil
}

// A nil map or slice stays nil, and a set one is never shared.
func toPolicy(in ModelPolicy) client.ModelPolicy {
	out := client.ModelPolicy{DefaultHarness: in.DefaultHarness}
	if in.Harnesses != nil {
		out.Harnesses = make(map[string]client.ModelHarnessPolicy, len(in.Harnesses))
	}
	for name, harness := range in.Harnesses {
		mapped := client.ModelHarnessPolicy{DefaultModel: harness.DefaultModel}
		if harness.Models != nil {
			mapped.Models = make(map[string]client.ConfiguredModel, len(harness.Models))
		}
		for alias, model := range harness.Models {
			configured := client.ConfiguredModel{Model: model.Model}
			if model.DefaultEffort != nil {
				effort := *model.DefaultEffort
				configured.DefaultEffort = &effort
			}
			mapped.Models[alias] = configured
		}
		out.Harnesses[name] = mapped
	}
	return out
}

func toProfiles(in []BrowserModelProfile) []client.BrowserModelProfile {
	if in == nil {
		return nil
	}
	out := make([]client.BrowserModelProfile, len(in))
	for i, p := range in {
		out[i] = client.BrowserModelProfile{ID: p.ID, Executor: p.Executor, RuntimeModel: p.RuntimeModel, ModelID: p.ModelID, DefaultEffort: p.DefaultEffort, Mode: p.Mode, Required: toRequired(p.Required)}
		if p.Efforts != nil {
			out[i].Efforts = make([]client.BrowserModelEffort, len(p.Efforts))
		}
		for j, effort := range p.Efforts {
			out[i].Efforts[j] = client.BrowserModelEffort{Requested: effort.Requested, Resolved: effort.Resolved}
		}
	}
	return out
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
