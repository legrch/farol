// Package publication derives the Task source of one Computer publication from
// its saved facts and hands it to the join with the approval published with
// them. It does no IO, host qualification or Task admission.
package publication

import "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"

// Capability joins over the owner of the saved source, for the publications of
// one profile.
type Capability struct {
	sources   capability.TaskPublicationSources
	profileID string
}

var _ capability.TaskPublicationJoin = (*Capability)(nil)

// New joins what sources derives. Without one every derivation is refused.
func New(sources capability.TaskPublicationSources, profileID string) *Capability {
	return &Capability{sources: sources, profileID: profileID}
}
