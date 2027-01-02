package turn

import (
	"errors"

	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
)

var errModelSelectionInvalid = errors.New("chat_model_selection_invalid")

// ConfigureRead admits the model question before the read adapter hashes it.
func ConfigureRead(in *chatv1.ReadSubmit, cmd *readsvc.SubmitPreviewCommand) error {
	policy, profiles, err := modelPolicy(in.GetPolicy(), in.GetProfiles())
	if err != nil {
		return err
	}
	cmd.Policy, cmd.Profiles = policy, profiles
	return nil
}

// Reject duplicate names before a map can silently overwrite them.
func modelPolicy(policy *chatv1.TurnModelPolicy, sourceProfiles []*chatv1.TurnModelProfile) (selection.TaskPolicy, []selection.BrowserProfile, error) {
	p := selection.TaskPolicy{
		DefaultHarness: policy.GetDefaultHarness(),
		Harnesses:      make(map[string]selection.TaskHarness),
	}
	if len(policy.GetHarnesses()) < 1 || len(policy.GetHarnesses()) > 16 || len(sourceProfiles) < 1 || len(sourceProfiles) > 128 {
		return p, nil, errModelSelectionInvalid
	}
	for _, h := range policy.GetHarnesses() {
		if _, exists := p.Harnesses[h.GetName()]; exists || len(h.GetModels()) < 1 || len(h.GetModels()) > 64 {
			return p, nil, errModelSelectionInvalid
		}
		mapped := selection.TaskHarness{
			DefaultModel: h.GetDefaultModel(),
			Models:       make(map[string]selection.TaskModel),
		}
		for _, m := range h.GetModels() {
			if _, exists := mapped.Models[m.GetAlias()]; exists {
				return p, nil, errModelSelectionInvalid
			}
			mapped.Models[m.GetAlias()] = selection.TaskModel{
				Model:         m.GetModel(),
				DefaultEffort: m.DefaultEffort,
			}
		}
		p.Harnesses[h.GetName()] = mapped
	}
	profiles := make([]selection.BrowserProfile, 0, len(sourceProfiles))
	for _, profile := range sourceProfiles {
		if len(profile.GetEfforts()) < 1 || len(profile.GetEfforts()) > 32 {
			return p, nil, errModelSelectionInvalid
		}
		pairs := make([]selection.BrowserEffort, 0, len(profile.GetEfforts()))
		for _, pair := range profile.GetEfforts() {
			pairs = append(pairs, selection.BrowserEffort{
				Requested: pair.GetRequested(),
				Resolved:  pair.GetResolved(),
			})
		}
		profiles = append(profiles, selection.BrowserProfile{
			ID:            profile.GetId(),
			Executor:      profile.GetExecutor(),
			RuntimeModel:  profile.GetRuntimeModel(),
			ModelID:       profile.GetModelId(),
			DefaultEffort: profile.GetDefaultEffort(),
			Mode:          profile.GetMode(),
			Efforts:       pairs,
			Required:      controls(profile.GetRequired()),
		})
	}
	return p, profiles, nil
}
