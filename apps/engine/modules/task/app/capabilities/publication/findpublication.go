package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// FindPublication is what the publication of facts carries for this profile: nil facts
// for one that says nothing of Task, and the grant of the approval published
// with them. No selection is an absent source, which clears an earlier one. It
// asks the source's owner for the source of the facts, adds what was measured
// beside them and joins it with the grant. Every failure is a refusal: there is
// no fallback to an earlier source.
func (c *Capability) FindPublication(ctx context.Context, input capabilityport.FindPublicationParams) (*publication.Publication, error) {
	facts, grant := input.Facts, input.Grant

	if facts == nil {
		return nil, nil
	}
	if c.sources == nil || ctx == nil || ctx.Err() != nil || facts.NowMillis < -int64(publication.MaxGeneration) || facts.NowMillis > int64(publication.MaxGeneration) {
		return nil, domain.ErrUnavailable
	}
	source, err := c.sources.FindSource(ctx, capabilityport.FindSourceParams{
		Snapshot:    facts.Snapshot,
		NowMillis:   facts.NowMillis,
		JournalOnly: grant.JournalOnly,
	})
	if ctx.Err() != nil || err != nil {
		return nil, domain.ErrUnavailable
	}
	if source != nil {
		// Nothing of the controls is saved: they come beside the saved facts.
		if !source.WellFormed(grant.JournalOnly) || !facts.Controls.WellFormed() {
			return nil, domain.ErrUnavailable
		}
		source = source.With(facts.Controls)
	}
	selection, err := publication.Join(c.profileID, source, grant)
	if err != nil {
		return nil, err
	}
	return selection, nil
}
