package task

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// NewOwned is the production constructor seam. Boot supplies a selected route
// from the same concrete owner used by inbound/peers/admission. New remains an
// unowned policy/retained-observation constructor and cannot produce admission.
func NewOwned(j repo.SelectedJournal, a peer.Authority, providers map[task.Provider]client.Provider, d peer.Delivery, fingerprint client.Fingerprint, progress client.ProgressFactory) (*Service, error) {
	if j == nil {
		return nil, task.ErrUnavailable
	}
	selected := j.Selection()
	binding := task.AdmissionBinding{OwnerID: selected.OwnerID, SessionID: selected.SessionID, TaskID: selected.TaskID,
		TaskEpoch: selected.TaskEpoch, ParticipantID: selected.ParticipantID, TurnID: selected.TurnID}
	if !binding.Valid() {
		return nil, task.ErrInvalid
	}
	s, err := New(j, a, providers, d, fingerprint, progress)
	if err != nil {
		return nil, err
	}
	s.owned, s.selected = j, binding
	return s, nil
}

func (s *Service) fence() {
	if s.owned != nil {
		s.owned.Fence()
	}
}

// sendable asks the owned route once more after the last wait before an effect.
func (s *Service) sendable(action task.Action) error {
	if s.owned == nil {
		return nil
	}
	err := s.owned.Sendable(action)
	if err != nil {
		s.fence()
	}
	return err
}
