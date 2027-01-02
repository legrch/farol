package document

import (
	"bytes"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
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

// MaxParticipants is the most participants that a write adds up to.
const MaxParticipants = 256

// MaxReadStateBytes guards a read of the snapshot against corruption.
const MaxReadStateBytes = 16 * 1024 * 1024

// Binding names the profile, owner and Computer whose store this is.
type Binding struct {
	ProfileID  string
	OwnerID    string
	ComputerID string
}

// State is the current view that a snapshot holds.
type State struct {
	Revision     uint64
	Generation   uint64
	SeenApproval bool
	Approval     *authority.Approval
	Participants map[string]RetainedParticipant
}

// RetainedParticipant is a participant and whether it is revoked.
type RetainedParticipant struct {
	Value   authority.Participant
	Revoked bool
}

func marshalDocument(d document) ([]byte, error) {
	raw, err := json.Marshal(d)
	if err != nil || len(raw)+1 > MaxReadStateBytes {
		return nil, fault.Refuse(err)
	}
	return append(raw, '\n'), nil
}

// encodeDocument is the only writer encoding; it never exceeds the 0.5.24
// bounds, even when the current state came from a later release's snapshot.
func encodeDocument(d document) ([]byte, error) {
	if len(d.Participants) > MaxParticipants {
		return nil, fault.Refuse()
	}
	raw, err := marshalDocument(d)
	if err != nil || len(raw) > maxStateBytes {
		return nil, fault.Refuse(err)
	}
	return raw, nil
}

// EncodeState is the bytes of a snapshot within the write bounds.
func EncodeState(b Binding, s State) ([]byte, error) {
	return encodeDocument(stateDocument(b, s))
}

// EncodeNextState encodes a write of next over previous. Only a write that
// adds nothing to a snapshot already above a 0.5.24 bound skips the write
// bounds, so that a revocation or a renewal is never refused there: it keeps a
// count above the bound, or adds neither a participant nor a byte beside its
// revision number. It stays within the read guard and canonical.
func EncodeNextState(b Binding, previous, next State) ([]byte, error) {
	kept := len(next.Participants) <= len(previous.Participants)
	if kept && len(next.Participants) > MaxParticipants {
		return marshalDocument(stateDocument(b, next))
	}
	raw, err := EncodeState(b, next)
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

// DecodeState reads a snapshot and refuses all that is not canonical and valid.
func DecodeState(b Binding, raw []byte) (State, error) {
	s := State{Participants: map[string]RetainedParticipant{}}
	var d document
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > MaxReadStateBytes {
		return s, fault.Unavailable()
	}
	if err := dec.Decode(&d); err != nil {
		return s, fault.Refuse(err)
	}
	if d.Schema != 1 || d.ProfileID != b.ProfileID || d.OwnerID != b.OwnerID || d.ComputerID != b.ComputerID || d.Participants == nil {
		return s, fault.Unavailable()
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
		return s, fault.Unavailable()
	}
	if s.Approval != nil && (!ValidApproval(*s.Approval, b) || s.Approval.Generation != s.Generation) {
		return s, fault.Unavailable()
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
			return s, fault.Unavailable()
		}
		s.Participants[id] = RetainedParticipant{p, v.Revoked}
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
		return s, fault.Refuse(err)
	}
	for id, r := range s.Participants {
		seen := map[string]bool{id: true}
		p := r.Value
		for p.ParentParticipantID != "" {
			parent, ok := s.Participants[p.ParentParticipantID]
			if !ok || seen[p.ParentParticipantID] || (!r.Revoked && parent.Revoked) || parent.Value.Grant.Identity != r.Value.Grant.Identity || parent.Value.Grant.AuthorityID != r.Value.Grant.AuthorityID {
				return s, fault.Unavailable()
			}
			child := p
			ceiling := parent.Value
			if child.Grant.FilePolicy != ceiling.Grant.FilePolicy || child.Grant.ComputerGeneration != ceiling.Grant.ComputerGeneration || child.Grant.ComputerID != ceiling.Grant.ComputerID || child.Grant.ExpiresAt.After(ceiling.Grant.ExpiresAt) {
				return s, fault.Unavailable()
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
				return s, fault.Refuse(err)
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
					return s, fault.Unavailable()
				}
			}
			seen[p.ParentParticipantID] = true
			p = parent.Value
		}
	}
	return s, nil
}

// CopyParticipant is a copy that shares nothing with value.
func CopyParticipant(value authority.Participant) authority.Participant {
	value.Grant = value.Grant.Clone()
	return value
}

// CopyApproval is a copy that shares nothing with value. An empty list becomes an
// absent one, as the stored form has it.
func CopyApproval(value authority.Approval) authority.Approval {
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
