package access

import (
	"context"
	"reflect"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

func (s *Repo) updateApproval(ctx context.Context, revision uint64, value authority.Approval, withPublication func(func() error) error) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, revision)
	if err != nil {
		return err
	}
	if !document.ValidApproval(value, s.binding) {
		return invalid()
	}
	now, err := s.now()
	if err != nil {
		return err
	}
	if now.After(value.ExpiresAt) {
		return authority.Fail("AUTHORITY_EXPIRED", "computer-approval")
	}
	if n.SeenApproval {
		if value.Generation < n.Generation || value.Generation == n.Generation && n.Approval == nil {
			return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
		}
		if value.Generation == n.Generation {
			before := document.CopyApproval(*n.Approval)
			after := document.CopyApproval(value)
			before.ExpiresAt = after.ExpiresAt
			if !reflect.DeepEqual(document.EncodeApproval(before), document.EncodeApproval(after)) {
				return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
			}
		}
	}
	value = document.CopyApproval(value)
	n.Approval = &value
	n.Generation = value.Generation
	n.SeenApproval = true
	// A larger approval can pass the bounds by itself, and no connection admits
	// anyone before it is saved.
	if _, err := document.EncodeNextState(s.binding, s.current, n); err != nil {
		s.makeRoom(&n)
	}
	return s.commitWithPublication(ctx, n, withPublication)
}
func (s *Repo) Admit(ctx context.Context, params repoport.AdmitParticipantParams) (*authority.Participant, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, params.Revision)
	if err != nil {
		return nil, err
	}
	if params.Admission.OwnerID != s.binding.OwnerID || params.Admission.ComputerID != s.binding.ComputerID || !document.Identifier(params.Admission.SessionID, 120) || !document.Identifier(params.Admission.TaskID, 120) || !document.Identifier(params.Admission.AuthorityID, 120) || !document.Identifier(params.Participant.ParticipantID, 120) || !document.ValidPolicy(params.Admission.Policy) {
		return nil, invalid()
	}
	if n.Approval == nil {
		return nil, authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-policy")
	}
	now, err := s.now()
	if err != nil {
		return nil, err
	}
	g, err := authority.Derive(*n.Approval, params.Admission, now)
	if err != nil {
		return nil, err
	}
	p, err := authority.Create(*g, params.Participant)
	if err != nil {
		return nil, err
	}
	if existing, ok := n.Participants[p.ParticipantID]; ok {
		if existing.Revoked || !reflect.DeepEqual(document.EncodeParticipant(existing.Value, false), document.EncodeParticipant(*p, false)) {
			return nil, authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
		}
		// This holder answered for it, so it is no longer only an earlier one's.
		delete(s.earlier, p.ParticipantID)
		out := document.CopyParticipant(existing.Value)
		return &out, nil
	}
	if s.removed[p.ParticipantID] {
		return nil, authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	if err = s.insert(&n, document.CopyParticipant(*p)); err != nil {
		return nil, err
	}
	if err = s.commit(ctx, n); err != nil {
		return nil, err
	}
	out := document.CopyParticipant(*p)
	return &out, nil
}

// insert adds a new participant to the next snapshot, making room where only
// that lets it be written.
func (s *Repo) insert(n *document.State, value authority.Participant) error {
	n.Participants[value.ParticipantID] = document.RetainedParticipant{Value: value}
	if _, err := document.EncodeState(s.binding, *n); err == nil {
		return nil
	}
	s.makeRoom(n)
	if len(n.Participants) > document.MaxParticipants {
		return fault.Unavailable()
	}
	return nil
}

// makeRoom removes from the next snapshot, one that would pass the write
// bounds, every participant that is provably gone: a revoked one, and one that
// an earlier holder of this store admitted. A holder keeps the participants it
// works with in memory only, so none of the latter can be used again, and an
// unfinished effect carries its own binding in its journal. The parents of a
// participant that stays, stay with it. What this holder admitted and did not
// revoke is never removed: at that bound the write refuses. Only a write that
// needs the room calls it: a withdrawal reads its revoked entries back.
func (s *Repo) makeRoom(n *document.State) {
	stays := map[string]bool{}
	for id, p := range n.Participants {
		if p.Revoked || s.earlier[id] {
			continue
		}
		for at := id; at != "" && !stays[at]; at = n.Participants[at].Value.ParentParticipantID {
			stays[at] = true
		}
	}
	for id := range n.Participants {
		if !stays[id] {
			delete(n.Participants, id)
			s.removed[id] = true
		}
	}
}

func invalid() *domain.AuthorityFailure {
	return authority.Fail("AUTHORITY_INFLATION_DENIED", "task-admission")
}
