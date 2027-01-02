package access

import (
	"bytes"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The private snapshot is not a wire protocol or a replacement journal. It
// retains the existing authority values, including revoked identities, as one
// bounded current view. Counters are lossless decimal strings; expiry is the
// existing positive, safe Unix millisecond value.
//
// Writes keep the 0.5.24 reader's bounds (1 MiB, 256 participants), so the
// retained predecessor opens every snapshot this build writes from one within
// them. A snapshot already above 256 participants (a later release's, after a
// rollback) may still be rewritten without growing, so revocation and renewal
// are never blocked; Admit first removes the participants that are
// gone (see insert), which brings it within the bounds. Reads accept a
// later release's larger snapshot: no participant count limit, only a 16 MiB
// corruption guard. A one-workspace participant encodes to about 700 bytes, so
// the guard holds over 20,000 of them; every Store call rereads and hashes the
// whole snapshot, which bounds that cost too.
const maxStateBytes = 1024 * 1024
const maxParticipants = 256
const maxReadStateBytes = 16 * 1024 * 1024

type Binding struct {
	ProfileID  string
	OwnerID    string
	ComputerID string
}
type state struct {
	Revision     uint64
	Generation   uint64
	SeenApproval bool
	Approval     *authority.Approval
	Participants map[string]retainedParticipant
}
type retainedParticipant struct {
	Value   authority.Participant
	Revoked bool
}

func marshalDocument(d document) ([]byte, error) {
	raw, err := json.Marshal(d)
	if err != nil || len(raw)+1 > maxReadStateBytes {
		return nil, refuse(err)
	}
	return append(raw, '\n'), nil
}

// encodeDocument is the only writer encoding; it never exceeds the 0.5.24
// bounds, even when the current state came from a later release's snapshot.
func encodeDocument(d document) ([]byte, error) {
	if len(d.Participants) > maxParticipants {
		return nil, refuse()
	}
	raw, err := marshalDocument(d)
	if err != nil || len(raw) > maxStateBytes {
		return nil, refuse(err)
	}
	return raw, nil
}
func encodeState(b Binding, s state) ([]byte, error) {
	return encodeDocument(stateDocument(b, s))
}

// encodeNextState encodes a write of next over previous. Only a write that
// adds nothing to a snapshot already above a 0.5.24 bound skips the write
// bounds, so that a revocation or a renewal is never refused there: it keeps a
// count above the bound, or adds neither a participant nor a byte beside its
// revision number. It stays within the read guard and canonical.
func encodeNextState(b Binding, previous, next state) ([]byte, error) {
	kept := len(next.Participants) <= len(previous.Participants)
	if kept && len(next.Participants) > maxParticipants {
		return marshalDocument(stateDocument(b, next))
	}
	raw, err := encodeState(b, next)
	if err == nil || !kept {
		return raw, err
	}
	measured := next
	measured.Revision = previous.Revision
	was, wasErr := marshalDocument(stateDocument(b, previous))
	now, nowErr := marshalDocument(stateDocument(b, measured))
	if wasErr != nil || nowErr != nil || len(now) > len(was) {
		return nil, err
	}
	return marshalDocument(stateDocument(b, next))
}
func decodeState(b Binding, raw []byte) (state, error) {
	s := state{Participants: map[string]retainedParticipant{}}
	var d document
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > maxReadStateBytes {
		return s, unavailable()
	}
	if err := dec.Decode(&d); err != nil {
		return s, refuse(err)
	}
	if d.Schema != 1 || d.ProfileID != b.ProfileID || d.OwnerID != b.OwnerID || d.ComputerID != b.ComputerID || d.Participants == nil {
		return s, unavailable()
	}
	var err error
	if s.Revision, err = counter(d.Revision); err != nil {
		return s, err
	}
	if s.Generation, err = counter(d.Generation); err != nil {
		return s, err
	}
	s.SeenApproval = d.SeenApproval
	if s.Approval, err = decodeApproval(d.Approval); err != nil {
		return s, err
	}
	if !s.SeenApproval && (s.Generation != 0 || s.Approval != nil || len(d.Participants) != 0) {
		return s, unavailable()
	}
	if s.Approval != nil && (!validApproval(*s.Approval, b) || s.Approval.Generation != s.Generation) {
		return s, unavailable()
	}
	for id, v := range d.Participants {
		epoch, err := counter(v.TaskEpoch)
		if err != nil {
			return s, err
		}
		gen, err := counter(v.ComputerGeneration)
		if err != nil {
			return s, err
		}
		p := authority.Participant{
			ParticipantID:       v.ParticipantID,
			ParentParticipantID: v.ParentParticipantID,
			Role:                v.Role,
			MutationOwnership:   v.MutationOwnership,
			Grant: authority.Grant{
				Identity: authority.Identity{
					OwnerID:   v.OwnerID,
					SessionID: v.SessionID,
					TaskID:    v.TaskID,
					TaskEpoch: epoch,
				},
				AuthorityID:        v.AuthorityID,
				ComputerID:         v.ComputerID,
				ComputerGeneration: gen,
				Policy:             decodePolicy(v.Policy),
			},
		}
		if id != p.ParticipantID || !validParticipant(p, b) || gen > s.Generation {
			return s, unavailable()
		}
		s.Participants[id] = retainedParticipant{p, v.Revoked}
	}
	// Preserve only the optional legacy field presence from the input. Every
	// other field must still match the canonical, validated state encoding;
	// duplicate, null, missing required and differently cased keys refuse.
	current := stateDocument(b, s)
	if current.Approval != nil && d.Approval.FilePolicy != nil {
		current.Approval.FilePolicy = d.Approval.FilePolicy
	}
	for id, v := range d.Participants {
		p := current.Participants[id]
		p.Policy.FilePolicy = v.Policy.FilePolicy
		current.Participants[id] = p
	}
	canonical, err := marshalDocument(current)
	if err != nil || !bytes.Equal(canonical, raw) {
		return s, refuse(err)
	}
	for id, r := range s.Participants {
		seen := map[string]bool{id: true}
		p := r.Value
		for p.ParentParticipantID != "" {
			parent, ok := s.Participants[p.ParentParticipantID]
			if !ok || seen[p.ParentParticipantID] || (!r.Revoked && parent.Revoked) || parent.Value.Grant.Identity != r.Value.Grant.Identity || parent.Value.Grant.AuthorityID != r.Value.Grant.AuthorityID {
				return s, unavailable()
			}
			child := p
			ceiling := parent.Value
			if child.Grant.FilePolicy != ceiling.Grant.FilePolicy || child.Grant.ComputerGeneration != ceiling.Grant.ComputerGeneration || child.Grant.ComputerID != ceiling.Grant.ComputerID || child.Grant.ExpiresAt.After(ceiling.Grant.ExpiresAt) {
				return s, unavailable()
			}
			narrowed, err := authority.Delegate(ceiling, authority.Delegation{
				ParticipantAdmission: authority.ParticipantAdmission{
					ParticipantID:     child.ParticipantID,
					Role:              child.Role,
					MutationOwnership: child.MutationOwnership,
				},
				Narrowing: &authority.Narrowing{
					Workspaces:    child.Grant.Workspaces,
					ExcludedPaths: child.Grant.ExcludedPaths,
					Capabilities:  child.Grant.Capabilities,
					Network:       child.Grant.Network,
					Commands:      child.Grant.Commands,
				},
			})
			if err != nil {
				return s, refuse(err)
			}
			for _, required := range narrowed.Grant.ExcludedPaths {
				found := false
				for _, actual := range child.Grant.ExcludedPaths {
					if actual.WorkspaceID == required.WorkspaceID && actual.Path == required.Path {
						found = true
						break
					}
				}
				if !found {
					return s, unavailable()
				}
			}
			seen[p.ParentParticipantID] = true
			p = parent.Value
		}
	}
	return s, nil
}

func unavailable() *domain.AuthorityFailure {
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
}
func invalid() *domain.AuthorityFailure {
	return authority.Fail("AUTHORITY_INFLATION_DENIED", "task-admission")
}

// participant is a copy that shares nothing with value.
func participant(value authority.Participant) authority.Participant {
	value.Grant = value.Grant.Clone()
	return value
}

// approval is a copy that shares nothing with value. An empty list becomes an
// absent one, as the stored form has it.
func approval(value authority.Approval) authority.Approval {
	value.Workspaces = append([]authority.ApprovedWorkspace(nil), value.Workspaces...)
	for i, workspace := range value.Workspaces {
		if workspace.GitMetadata != nil {
			metadata := *workspace.GitMetadata
			value.Workspaces[i].GitMetadata = &metadata
		}
	}
	value.ExcludedPaths = append([]authority.Exclusion(nil), value.ExcludedPaths...)
	value.Capabilities = append([]authority.Capability(nil), value.Capabilities...)
	return value
}
