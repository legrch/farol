package task

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type Service struct {
	journal     repo.TurnJournal
	authority   peer.Authority
	providers   map[task.Provider]client.Provider
	delivery    peer.Delivery
	fingerprint client.Fingerprint
	progress    client.ProgressFactory
	owned       repo.SelectedJournal
	selected    task.AdmissionBinding
}

func New(j repo.TurnJournal, a peer.Authority, providers map[task.Provider]client.Provider, d peer.Delivery, fingerprint client.Fingerprint, progress client.ProgressFactory) (*Service, error) {
	if j == nil || a == nil || fingerprint == nil || progress == nil {
		return nil, task.ErrUnavailable
	}
	copy := make(map[task.Provider]client.Provider, len(providers))
	for k, v := range providers {
		copy[k] = v
	}
	return &Service{journal: j, authority: a, providers: copy, delivery: d, fingerprint: fingerprint, progress: progress}, nil
}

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
