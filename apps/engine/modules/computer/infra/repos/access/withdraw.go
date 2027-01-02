package access

import (
	"context"
	"errors"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// ValidateOriginalStopConnector is a read-only pre-effect check. It requires
// the still-owned first C7 Stop intent and the ORIGINAL connector binding;
// an inherited marker, arbitrary parent UUID or same-looking root is not enough.
func (s *Repo) ValidateOriginalStopConnector(ctx context.Context, p repoport.ValidateOriginalStopConnectorParams) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return err
	}
	entry, found := s.stops.Find(p.ParentID)
	if !found || s.activeStopID != p.ParentID || s.stopWithdrawn ||
		entry.Phase != journal.StopEffectIntent ||
		entry.Request.BuildID != p.BuildID ||
		entry.Request.BackendGeneration != p.BackendGeneration ||
		entry.Request.RuntimeID != p.RuntimeID ||
		entry.Request.ConnectorGeneration != p.ConnectorGeneration {
		return domain.ErrStopRefused
	}
	return nil
}

// WithdrawOriginalStopParticipant is narrowly scoped to the original admitted
// C7 Stop intent. Ordinary Status/Revoke remain closed during pending custody.
// This is the original connector's existing Store participant withdrawal, NOT
// approval revocation or permission to change an unrelated participant.
func (s *Repo) WithdrawOriginalStopParticipant(ctx context.Context, params repoport.WithdrawOriginalStopParticipantParams) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return err
	}
	original, ok := s.stops.Find(params.ParentID)
	if !ok || s.activeStopID != params.ParentID || s.stopWithdrawn ||
		original.Phase != journal.StopEffectIntent || params.ParticipantID == "" {
		return domain.ErrStopRefused
	}
	participant, ok := s.current.Participants[params.ParticipantID]
	if !ok || participant.Revoked || s.current.Revision == ^uint64(0) {
		return domain.ErrStopRefused
	}
	// Consume the in-memory original withdrawal BEFORE the first state effect.
	// Failure of a native/store receipt cannot be retried by a replacement UUID,
	// even if the original protected bytes remain unchanged.
	s.stopWithdrawn = true
	next, err := s.nextState(s.current.Revision)
	if err != nil {
		s.poisoned = true
		return err
	}
	revoked := map[string]bool{params.ParticipantID: true}
	for changed := true; changed; {
		changed = false
		for id, p := range next.Participants {
			if !revoked[id] && revoked[p.Value.ParentParticipantID] {
				revoked[id] = true
				changed = true
			}
		}
	}
	for id := range revoked {
		p := next.Participants[id]
		p.Revoked = true
		next.Participants[id] = p
	}
	if err = s.commit(ctx, next); err != nil {
		s.poisoned = true
		return err
	}
	// From here the withdrawal has committed. The Stop sentinel alone carries no
	// classification, so the connector owner would report it as a refusal.
	if ctx.Err() != nil {
		s.poisoned = true
		return committedUnknown(domain.ErrStopUnknown)
	}
	for id := range revoked {
		if !s.current.Participants[id].Revoked {
			s.poisoned = true
			return committedUnknown(domain.ErrStopUnknown)
		}
	}
	return nil
}

// committedUnknown is for a failure after the Store committed a participant
// withdrawal: the write stands whatever the cause says, so it is always unknown.
func committedUnknown(cause error) error {
	return errors.Join(authority.Fail("COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN", "authority-store"), cause)
}
