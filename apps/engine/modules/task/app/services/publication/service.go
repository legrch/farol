// Package publication derives the Task source of one Computer publication from
// its saved facts and joins it with the approval published with them. It is
// pure: no IO, ambient clock, host qualification or Task admission.
package publication

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

const (
	maxGeneration   uint64 = 9007199254740991
	maxGrant               = 12 * time.Hour
	writeAccess            = "write"
	writableSandbox        = "workspace-write"
)

// Service joins over the owner of the saved source.
type Service struct {
	sources capability.TaskPublicationSources
}

// New joins what sources derives. Without one every derivation is refused.
func New(sources capability.TaskPublicationSources) *Service { return &Service{sources: sources} }

// Profile answers the publications of one profile.
type Profile struct {
	Publication *Service
	ProfileID   string
}

var _ capability.TaskPublicationJoin = Profile{}

// Joined is what the publication of facts carries for this profile.
func (p Profile) Joined(ctx context.Context, facts *publication.Facts, grant publication.Grant) (*publication.Publication, *publication.Read, error) {
	out, err := p.Publication.Derive(ctx, DeriveQuery{ProfileID: p.ProfileID, Facts: facts, Grant: grant})
	if err != nil {
		return nil, nil, err
	}
	return out.Selection, out.Read, nil
}
