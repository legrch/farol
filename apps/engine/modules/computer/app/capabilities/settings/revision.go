package settings

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// sourceChanged is a durable document that is no longer the one a credential
// settlement was admitted against. It carries what the check read.
type sourceChanged struct {
	durable *document.Object
}

func (sourceChanged) Error() string { return "settings file moved on" }

// moves reports that a change moves what is being served: the approval, or what
// running Tasks were given. measured is a change that states a measurement.
func (s *Capability) moves(ctx context.Context, before, candidate, original *document.Object, measured bool) (bool, error) {
	if err := s.unmoved(original); err != nil {
		return false, err
	}
	// Before the authority is attached nothing is served that could be
	// withdrawn.
	if s.authority == nil {
		return false, nil
	}
	same, err := settings.SameApproval(before, candidate)
	if err != nil || !same {
		return !same, err
	}
	// A measurement travels with the change that states it, unless nothing can be
	// served now: a measurement alone refuses no write. After any other write
	// amend tells it to the publication in force.
	if measured && s.tellable(ctx) {
		return true, s.unmoved(original)
	}
	if s.deps.Tasks == nil {
		return false, errTasks
	}
	changed, err := s.deps.Tasks.Changed(ctx, peerport.ChangedParams{
		Before: before,
		After:  candidate,
	})
	if err != nil {
		return false, err
	}
	return changed, s.unmoved(original)
}
