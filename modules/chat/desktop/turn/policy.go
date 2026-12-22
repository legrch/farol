package turn

import (
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/client"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/modules/chat/domain/selection"
)

var errModelSelectionInvalid = errors.New("chat_model_selection_invalid")

// CataloguePolicy is ModelPolicy in the terms of the published model catalogue.
func CataloguePolicy(policy wire.ChatModelPolicy, sourceProfiles []wire.ChatBrowserModelProfile) (conversation.ModelPolicy, []conversation.BrowserModelProfile, error) {
	mapped, profiles, err := ModelPolicy(policy, sourceProfiles)
	if err != nil {
		return conversation.ModelPolicy{}, nil, err
	}
	out := conversation.ModelPolicy{DefaultHarness: mapped.DefaultHarness, Harnesses: make(map[string]conversation.ModelHarnessPolicy, len(mapped.Harnesses))}
	for name, harness := range mapped.Harnesses {
		models := make(map[string]conversation.ConfiguredModel, len(harness.Models))
		for alias, model := range harness.Models {
			published := conversation.ConfiguredModel{Model: model.Model}
			if model.DefaultEffort != nil {
				effort := *model.DefaultEffort
				published.DefaultEffort = &effort
			}
			models[alias] = published
		}
		out.Harnesses[name] = conversation.ModelHarnessPolicy{DefaultModel: harness.DefaultModel, Models: models}
	}
	published := make([]conversation.BrowserModelProfile, len(profiles))
	for i, p := range profiles {
		efforts := make([]conversation.BrowserModelEffort, len(p.Efforts))
		for j, effort := range p.Efforts {
			efforts[j] = conversation.BrowserModelEffort{Requested: effort.Requested, Resolved: effort.Resolved}
		}
		published[i] = conversation.BrowserModelProfile{ID: p.ID, Executor: p.Executor, RuntimeModel: p.RuntimeModel, ModelID: p.ModelID, DefaultEffort: p.DefaultEffort, Mode: p.Mode, Efforts: efforts,
			Required: conversation.RequiredControls{Model: p.Required.Model, Effort: p.Required.Effort, Mode: p.Required.Mode, Connector: p.Required.Connector}}
	}
	return out, published, nil
}

// ModelPolicy maps the wire arrays into the existing policy's maps. Wire arrays
// keep generated boundaries closed; duplicate names are refused here so that
// last-wins can never change their meaning.
func ModelPolicy(policy wire.ChatModelPolicy, sourceProfiles []wire.ChatBrowserModelProfile) (client.ModelPolicy, []client.BrowserModelProfile, error) {
	p := client.ModelPolicy{DefaultHarness: policy.DefaultHarness, Harnesses: make(map[string]client.ModelHarnessPolicy)}
	if len(policy.Harnesses) < 1 || len(policy.Harnesses) > 16 || len(sourceProfiles) < 1 || len(sourceProfiles) > 128 {
		return p, nil, errModelSelectionInvalid
	}
	for _, h := range policy.Harnesses {
		if _, exists := p.Harnesses[h.Name]; exists || len(h.Models) < 1 || len(h.Models) > 64 {
			return p, nil, errModelSelectionInvalid
		}
		mapped := client.ModelHarnessPolicy{DefaultModel: h.DefaultModel, Models: make(map[string]client.ConfiguredModel)}
		for _, m := range h.Models {
			if _, exists := mapped.Models[m.Alias]; exists {
				return p, nil, errModelSelectionInvalid
			}
			mapped.Models[m.Alias] = client.ConfiguredModel{Model: m.Model, DefaultEffort: m.DefaultEffort}
		}
		p.Harnesses[h.Name] = mapped
	}
	profiles := make([]client.BrowserModelProfile, 0, len(sourceProfiles))
	for _, profile := range sourceProfiles {
		if len(profile.Efforts) < 1 || len(profile.Efforts) > 32 {
			return p, nil, errModelSelectionInvalid
		}
		pairs := make([]client.BrowserModelEffort, 0, len(profile.Efforts))
		for _, pair := range profile.Efforts {
			pairs = append(pairs, client.BrowserModelEffort{Requested: pair.Requested, Resolved: pair.Resolved})
		}
		profiles = append(profiles, client.BrowserModelProfile{ID: profile.Id, Executor: profile.Executor, RuntimeModel: profile.RuntimeModel, ModelID: profile.ModelId, DefaultEffort: profile.DefaultEffort, Mode: profile.Mode, Efforts: pairs, Required: selection.RequiredControls{Model: profile.Required.Model, Effort: profile.Required.Effort, Mode: profile.Required.Mode, Connector: profile.Required.Connector}})
	}
	return p, profiles, nil
}
