package access

import (
	"context"
	"reflect"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// These methods are a trusted composition seam, not wire methods. Approval
// input comes only from current owner consent; task/participant input comes from
// the trusted admission owner. A caller body cannot supply either proof.
func (s *Store) UpdateApproval(ctx context.Context, revision uint64, value authority.Approval) error {
	return s.updateApproval(ctx, revision, value, nil)
}

// UpdateApprovalWithPublication keeps the same Store CAS and policy checks.
// Trusted composition holds current consent around one final snapshot rename;
// staging, durability and readback stay outside those authority gates. The
// callback is synchronous, calls publish exactly once only if current, and must
// not reenter Store. No wire request can supply this guard.
func (s *Store) UpdateApprovalWithPublication(ctx context.Context, revision uint64, value authority.Approval, withPublication func(func() error) error) error {
	if withPublication == nil {
		return unavailable()
	}
	return s.updateApproval(ctx, revision, value, withPublication)
}

func (s *Store) updateApproval(ctx context.Context, revision uint64, value authority.Approval, withPublication func(func() error) error) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, revision)
	if err != nil {
		return err
	}
	if !validApproval(value, s.binding) {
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
			before := approval(*n.Approval)
			after := approval(value)
			before.ExpiresAt = after.ExpiresAt
			if !reflect.DeepEqual(encodeApproval(before), encodeApproval(after)) {
				return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
			}
		}
	}
	value = approval(value)
	n.Approval = &value
	n.Generation = value.Generation
	n.SeenApproval = true
	// A larger approval can pass the bounds by itself, and no connection admits
	// anyone before it is saved.
	if _, err := encodeNextState(s.binding, s.current, n); err != nil {
		s.makeRoom(&n)
	}
	return s.commitWithPublication(ctx, n, withPublication)
}
func (s *Store) RevokeApproval(ctx context.Context, revision uint64) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, revision)
	if err != nil {
		return err
	}
	// Preserve the seen generation. Reissue after revocation needs a later owner
	// approval generation; a cached startup approval cannot resurrect consent.
	n.Approval = nil
	n.SeenApproval = true
	if err := s.commit(ctx, n); err != nil {
		return err
	}
	// An explicit owner revocation invalidates the former current binding even
	// if the same path is later approved again under a new generation.
	s.currentContinuity = nil
	return nil
}
func (s *Store) Admit(ctx context.Context, revision uint64, input authority.Admission, identity authority.ParticipantAdmission) (*authority.Participant, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, revision)
	if err != nil {
		return nil, err
	}
	if input.OwnerID != s.binding.OwnerID || input.ComputerID != s.binding.ComputerID || !identifier(input.SessionID, 120) || !identifier(input.TaskID, 120) || !identifier(input.AuthorityID, 120) || !identifier(identity.ParticipantID, 120) || !validPolicy(input.Policy) {
		return nil, invalid()
	}
	if n.Approval == nil {
		return nil, authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-policy")
	}
	now, err := s.now()
	if err != nil {
		return nil, err
	}
	g, err := authority.Derive(*n.Approval, input, now)
	if err != nil {
		return nil, err
	}
	p, err := authority.Create(*g, identity)
	if err != nil {
		return nil, err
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

// insert adds a new participant to the next snapshot, making room where only
// that lets it be written.
func (s *Store) insert(n *state, value authority.Participant) error {
	n.Participants[value.ParticipantID] = retainedParticipant{Value: value}
	if _, err := encodeState(s.binding, *n); err == nil {
		return nil
	}
	s.makeRoom(n)
	if len(n.Participants) > maxParticipants {
		return unavailable()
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
func (s *Store) makeRoom(n *state) {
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
func (s *Store) Delegate(ctx context.Context, revision uint64, parentID string, input authority.Delegation) (*authority.Participant, error) {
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
func (s *Store) RevokeParticipant(ctx context.Context, revision uint64, id string) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	n, err := s.next(ctx, revision)
	if err != nil {
		return err
	}
	if _, ok := n.Participants[id]; !ok {
		// One removed to make room had ended: revoking it again changes nothing.
		if s.removed[id] {
			return s.commit(ctx, n)
		}
		return authority.Fail("COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store")
	}
	revoked := map[string]bool{id: true}
	for changed := true; changed; {
		changed = false
		for id, p := range n.Participants {
			if !revoked[id] && revoked[p.Value.ParentParticipantID] {
				revoked[id] = true
				changed = true
			}
		}
	}
	for id := range revoked {
		p := n.Participants[id]
		p.Revoked = true
		n.Participants[id] = p
	}
	return s.commit(ctx, n)
}
