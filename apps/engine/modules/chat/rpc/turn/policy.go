package turn

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
)

var errModelSelectionInvalid = errors.New("chat_model_selection_invalid")

// Policy maps the lists of the contract into the existing policy's maps, for a
// start and, through boot, for the read-only task's Send. Lists keep generated
// boundaries closed; duplicate names are refused here so that last-wins can
// never change their meaning.
func Policy(policy *chatv1.TurnModelPolicy, sourceProfiles []*chatv1.TurnModelProfile) (client.ModelPolicy, []client.BrowserModelProfile, error) {
	p := client.ModelPolicy{DefaultHarness: policy.GetDefaultHarness(), Harnesses: make(map[string]client.ModelHarnessPolicy)}
	if len(policy.GetHarnesses()) < 1 || len(policy.GetHarnesses()) > 16 || len(sourceProfiles) < 1 || len(sourceProfiles) > 128 {
		return p, nil, errModelSelectionInvalid
	}
	for _, h := range policy.GetHarnesses() {
		if _, exists := p.Harnesses[h.GetName()]; exists || len(h.GetModels()) < 1 || len(h.GetModels()) > 64 {
			return p, nil, errModelSelectionInvalid
		}
		mapped := client.ModelHarnessPolicy{DefaultModel: h.GetDefaultModel(), Models: make(map[string]client.ConfiguredModel)}
		for _, m := range h.GetModels() {
			if _, exists := mapped.Models[m.GetAlias()]; exists {
				return p, nil, errModelSelectionInvalid
			}
			mapped.Models[m.GetAlias()] = client.ConfiguredModel{Model: m.GetModel(), DefaultEffort: m.DefaultEffort}
		}
		p.Harnesses[h.GetName()] = mapped
	}
	profiles := make([]client.BrowserModelProfile, 0, len(sourceProfiles))
	for _, profile := range sourceProfiles {
		if len(profile.GetEfforts()) < 1 || len(profile.GetEfforts()) > 32 {
			return p, nil, errModelSelectionInvalid
		}
		pairs := make([]client.BrowserModelEffort, 0, len(profile.GetEfforts()))
		for _, pair := range profile.GetEfforts() {
			pairs = append(pairs, client.BrowserModelEffort{Requested: pair.GetRequested(), Resolved: pair.GetResolved()})
		}
		profiles = append(profiles, client.BrowserModelProfile{ID: profile.GetId(), Executor: profile.GetExecutor(), RuntimeModel: profile.GetRuntimeModel(), ModelID: profile.GetModelId(), DefaultEffort: profile.GetDefaultEffort(), Mode: profile.GetMode(), Efforts: pairs, Required: controls(profile.GetRequired())})
	}
	return p, profiles, nil
}
