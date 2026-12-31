package access

import (
	"context"
	"reflect"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func (s *Repo) Delegate(ctx context.Context, revision uint64, parentID string, input authority.Delegation) (*authority.Participant, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, revision)
	if err != nil {
		return nil, err
	}
	parent, ok := n.Participants[parentID]
	if !ok || parent.Revoked {
		return nil, authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store")
	}
	if n.Approval == nil {
		return nil, authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-policy")
	}
	if parent.Value.Grant.ComputerGeneration != n.Approval.Generation || !n.Approval.FilePolicy.Valid() || parent.Value.Grant.FilePolicy != n.Approval.FilePolicy {
		return nil, authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
	}
	now, err := s.now()
	if err != nil {
		return nil, err
	}
	if now.After(parent.Value.Grant.ExpiresAt) || now.After(n.Approval.ExpiresAt) {
		return nil, authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	p, err := authority.Delegate(parent.Value, input)
	if err != nil {
		return nil, err
	}
	if !validParticipant(*p, s.binding) {
		return nil, invalid()
	}
	if existing, ok := n.Participants[p.ParticipantID]; ok {
		if existing.Revoked || !reflect.DeepEqual(encodeParticipant(existing.Value, false), encodeParticipant(*p, false)) {
			return nil, authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
		}
		// This holder answered for it, so it is no longer only an earlier one's.
		delete(s.earlier, p.ParticipantID)
		out := participant(existing.Value)
		return &out, nil
	}
	if s.removed[p.ParticipantID] {
		return nil, authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	if err = s.insert(&n, participant(*p)); err != nil {
		return nil, err
	}
	if err = s.commit(ctx, n); err != nil {
		return nil, err
	}
	out := participant(*p)
	return &out, nil
}
