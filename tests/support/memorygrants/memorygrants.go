// Package memorygrants stands in for the native access store in tests that need
// approvals and participants alone.
package memorygrants

import (
	"context"
	"sync"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Grants holds what a test put.
type Grants struct {
	mutex        sync.RWMutex
	participants map[string]authority.Participant
	approvals    map[string]authority.Approval
}

// New holds nothing.
func New() *Grants {
	return &Grants{
		participants: map[string]authority.Participant{},
		approvals:    map[string]authority.Approval{},
	}
}
func (r *Grants) PutParticipant(value authority.Participant) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.participants[value.ParticipantID] = value.Clone()
}
func (r *Grants) PutApproval(value authority.Approval) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.approvals[value.ComputerID] = value.Clone()
}
func (r *Grants) RevokeParticipant(id string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	delete(r.participants, id)
}
func (r *Grants) RevokeApproval(id string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	delete(r.approvals, id)
}

func (r *Grants) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	r.mutex.RLock()
	defer r.mutex.RUnlock()
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	snapshot := authority.Snapshot{}
	if value, ok := r.participants[id]; ok {
		copy := value.Clone()
		snapshot.Participant = &copy
		if current, ok := r.approvals[value.Grant.ComputerID]; ok {
			copy := current.Clone()
			snapshot.Approval = &copy
		}
	}
	return inspect(snapshot)
}
