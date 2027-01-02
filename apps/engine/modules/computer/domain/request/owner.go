package request

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Owned is the change that a command of the authority applies, for its
// announcement and the eventual write. buildID is the running build.
func Owned(change authority.Change, buildID string) (Change, error) {
	asked := Asked{
		Kind:     change.Kind,
		Now:      change.Now,
		Revision: change.Revision,
		Input:    change.Input,
	}
	owned, err := asked.Command(buildID)
	if err != nil || !admission.Applied(asked.Kind) || change.ReduceOnly && change.Kind != "commands" {
		return Change{}, domain.ErrPolicyInput
	}
	if change.Kind == "commands" {
		owned.Rule = reduction.CommandConsent(owned.Rule, change.ReduceOnly, change.CommandGeneration)
	}
	if !change.ReduceOnly {
		owned.Generation = change.Generation
	}
	return owned, nil
}

// RouteForgotten forgets the Task route, also where there is none: the revision
// moves.
func RouteForgotten() Change {
	return Change{
		Kind:       "clearCodexRoute",
		Edit:       settings.ClearRoute,
		Supersedes: true,
	}
}
