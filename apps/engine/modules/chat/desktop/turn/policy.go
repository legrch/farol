package turn

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var errModelSelectionInvalid = errors.New("chat_model_selection_invalid")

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
