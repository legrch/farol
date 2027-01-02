package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// Origin is minted only by a known successful consume. It is not a live
// conversation or execution capability. Trusted boot must not expose a reader
// until the exact paired journal successor and other startup owners open.
type Origin struct {
	owner  *Capability
	anchor repoport.HistoryAnchor
}

// Scope is the generation that consumed the predecessor.
func (o *Origin) Scope() journal.Scope { return o.anchor.Consumption.Next }

// Anchor is the exact Consume publication of this origin. An absent origin has
// the zero anchor, which no reader accepts.
func (o *Origin) Anchor() repoport.HistoryAnchor {
	if o == nil {
		return repoport.HistoryAnchor{}
	}
	return o.anchor
}

// WithCurrent holds the handoff guard over one step of a reader: admitted
// first, then the owner's own check and the known head, and only then the read.
// A nil read only checks. A later publication invalidates this origin even if
// an incorrectly composed authority stays active.
func (o *Origin) WithCurrent(ctx context.Context, admitted func() error, read func(repoport.HandoffHistoryStore) error) error {
	s := o.owner
	s.guard.Lock()
	defer s.guard.Unlock()
	if err := admitted(); err != nil {
		return err
	}
	if err := s.check(ctx); err != nil {
		return err
	}
	if s.knownHead != o.anchor.HeadDigest {
		return domain.ErrHandoffRefused
	}
	if read == nil {
		return nil
	}
	return read(s.store)
}

var _ capabilityport.HandoffHistory = (*Origin)(nil)
