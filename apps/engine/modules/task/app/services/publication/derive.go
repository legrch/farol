package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// DeriveQuery is what one publication says for Task: its facts, nil for one that
// says nothing of Task, and the grant of the approval published with them.
type DeriveQuery struct {
	ProfileID string
	Facts     *peer.TaskPublicationFacts
	Grant     peer.TaskGrant
}

// DeriveResult is what the publication carries for Task. Neither value is an
// absent source, which clears an earlier one.
type DeriveResult struct {
	Selection *peer.TaskPublication
	Read      *peer.TaskPublicationRead
}

// Derive asks the source's owner for the source of the facts, adds what was
// measured beside them and joins it with the grant. Every failure is a refusal:
// there is no fallback to an earlier source.
func (s *Service) Derive(ctx context.Context, query DeriveQuery) (*DeriveResult, error) {
	facts := query.Facts
	if facts == nil {
		return &DeriveResult{}, nil
	}
	if s.sources == nil || ctx == nil || ctx.Err() != nil || facts.NowMillis < -int64(maxGeneration) || facts.NowMillis > int64(maxGeneration) {
		return nil, task.ErrUnavailable
	}
	source, read, err := s.sources.Source(ctx, facts.Snapshot, facts.NowMillis)
	if ctx.Err() != nil || err != nil {
		return nil, task.ErrUnavailable
	}
	if source != nil {
		// Nothing of the controls is saved: they come beside the saved facts.
		if !verifySource(*source) || !verifyControls(facts.Controls) {
			return nil, task.ErrUnavailable
		}
		source = measured(*source, facts.Controls)
	}
	joined, err := s.Join(ctx, JoinQuery{ProfileID: query.ProfileID, Source: source, Read: read, Grant: query.Grant})
	if err != nil {
		return nil, err
	}
	return &DeriveResult{Selection: joined.Selection, Read: joined.Read}, nil
}

// measured is source with what was measured of its own executable. A measurement
// of another one says nothing of this.
func measured(source peer.TaskPublicationSource, controls *peer.TaskPublicationControls) *peer.TaskPublicationSource {
	if controls != nil && controls.ExecutableSHA256 == source.ExecutableSHA256 {
		// Only a Codex that was read and lacks the proof: a witness that is
		// missing for another reason says nothing of it.
		source.Measured = controls.MessageLacking
		source.Message, source.Interrupt = controls.Message, controls.Interrupt
	}
	return &source
}

// Profile answers the publications of one profile.
type Profile struct {
	Publication *Service
	ProfileID   string
}

var _ capability.TaskPublicationJoin = Profile{}

// Joined is what the publication of facts carries for this profile.
func (p Profile) Joined(ctx context.Context, facts *peer.TaskPublicationFacts, grant peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
	out, err := p.Publication.Derive(ctx, DeriveQuery{ProfileID: p.ProfileID, Facts: facts, Grant: grant})
	if err != nil {
		return nil, nil, err
	}
	return out.Selection, out.Read, nil
}
