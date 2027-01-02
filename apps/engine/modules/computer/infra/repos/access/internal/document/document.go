// Package document holds the stored forms of the access store and their limits.
// It touches no file.
package document

import (
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

type document struct {
	Schema       int                         `json:"schema"`
	ProfileID    string                      `json:"profileId"`
	OwnerID      string                      `json:"ownerId"`
	ComputerID   string                      `json:"computerId"`
	Revision     string                      `json:"revision"`
	Generation   string                      `json:"generation"`
	SeenApproval bool                        `json:"seenApproval"`
	Approval     *approvalValue              `json:"approval"`
	Participants map[string]participantValue `json:"participants"`
}

type rootValue struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
}

type gitValue struct {
	GitDirectory    string `json:"gitDirectory"`
	CommonDirectory string `json:"commonDirectory"`
}

type workspaceValue struct {
	WorkspaceID        string           `json:"workspaceId"`
	Root               string           `json:"root"`
	Access             authority.Access `json:"access"`
	RootIdentity       rootValue        `json:"rootIdentity"`
	GitMetadata        *gitValue        `json:"gitMetadata,omitempty"`
	GitHistoryApproved bool             `json:"gitHistoryApproved"`
	ShellVerified      bool             `json:"shellVerified"`
}

type scopeValue struct {
	WorkspaceID       string           `json:"workspaceId"`
	Root              string           `json:"root"`
	Mode              authority.Mode   `json:"mode"`
	Paths             []string         `json:"paths"`
	Access            authority.Access `json:"access"`
	RestrictionSource authority.Source `json:"restrictionSource"`
}

type exclusionValue struct {
	WorkspaceID       string           `json:"workspaceId"`
	Path              string           `json:"path"`
	RestrictionSource authority.Source `json:"restrictionSource"`
}

type policyValue struct {
	FilePolicy    *authority.FilePolicy  `json:"filePolicy,omitempty"`
	Workspaces    []scopeValue           `json:"workspaces"`
	ExcludedPaths []exclusionValue       `json:"excludedPaths"`
	Capabilities  []authority.Capability `json:"capabilities"`
	Network       authority.Network      `json:"network"`
	Commands      authority.Commands     `json:"commands"`
	ExpiresAt     int64                  `json:"expiresAt"`
}

type approvalValue struct {
	FilePolicy    *authority.FilePolicy  `json:"filePolicy,omitempty"`
	OwnerID       string                 `json:"ownerId"`
	ComputerID    string                 `json:"computerId"`
	Generation    string                 `json:"generation"`
	Workspaces    []workspaceValue       `json:"workspaces"`
	ExcludedPaths []exclusionValue       `json:"excludedPaths"`
	Capabilities  []authority.Capability `json:"capabilities"`
	Network       authority.Network      `json:"network"`
	Commands      authority.Commands     `json:"commands"`
	ExpiresAt     int64                  `json:"expiresAt"`
}

type participantValue struct {
	ParticipantID       string              `json:"participantId"`
	ParentParticipantID string              `json:"parentParticipantId"`
	Role                authority.Role      `json:"role"`
	MutationOwnership   authority.Ownership `json:"mutationOwnership"`
	AuthorityID         string              `json:"authorityId"`
	OwnerID             string              `json:"ownerId"`
	SessionID           string              `json:"sessionId"`
	TaskID              string              `json:"taskId"`
	TaskEpoch           string              `json:"taskEpoch"`
	ComputerID          string              `json:"computerId"`
	ComputerGeneration  string              `json:"computerGeneration"`
	Policy              policyValue         `json:"policy"`
	Revoked             bool                `json:"revoked"`
}

func decimal(v uint64) string {
	return strconv.FormatUint(v, 10)
}

func counter(v string) (uint64, error) {
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil || decimal(n) != v {
		return 0, fault.Refuse(err)
	}
	return n, nil
}

func encodeExclusions(in []authority.Exclusion) []exclusionValue {
	out := make([]exclusionValue, len(in))
	for i, v := range in {
		out[i] = exclusionValue{v.WorkspaceID, v.Path, v.RestrictionSource}
	}
	return out
}

func decodeExclusions(in []exclusionValue) []authority.Exclusion {
	out := make([]authority.Exclusion, len(in))
	for i, v := range in {
		out[i] = authority.Exclusion{
			WorkspaceID:       v.WorkspaceID,
			Path:              v.Path,
			RestrictionSource: v.RestrictionSource,
		}
	}
	return out
}

// Omit legacy mode on writes so existing missing-value snapshots retain their
// canonical bytes. The decoder also accepts a canonical explicit empty string.
func encodeFilePolicy(p authority.FilePolicy) *authority.FilePolicy {
	if p == authority.LegacyProtectedFiles {
		return nil
	}
	return &p
}

func decodeFilePolicy(p *authority.FilePolicy) authority.FilePolicy {
	if p == nil {
		return authority.LegacyProtectedFiles
	}
	return *p
}

func encodePolicy(p authority.Policy) policyValue {
	v := policyValue{
		FilePolicy:    encodeFilePolicy(p.FilePolicy),
		Workspaces:    make([]scopeValue, len(p.Workspaces)),
		ExcludedPaths: encodeExclusions(p.ExcludedPaths),
		Capabilities:  p.Capabilities,
		Network:       p.Network,
		Commands:      p.Commands,
		ExpiresAt:     p.ExpiresAt.UnixMilli(),
	}
	for i, s := range p.Workspaces {
		v.Workspaces[i] = scopeValue{s.WorkspaceID, s.Root, s.Mode, s.Paths, s.Access, s.RestrictionSource}
	}
	return v
}

func decodePolicy(v policyValue) authority.Policy {
	p := authority.Policy{
		FilePolicy:    decodeFilePolicy(v.FilePolicy),
		Workspaces:    make([]authority.Scope, len(v.Workspaces)),
		ExcludedPaths: decodeExclusions(v.ExcludedPaths),
		Capabilities:  v.Capabilities,
		Network:       v.Network,
		Commands:      v.Commands,
		ExpiresAt:     time.UnixMilli(v.ExpiresAt),
	}
	for i, s := range v.Workspaces {
		p.Workspaces[i] = authority.Scope{
			WorkspaceID:       s.WorkspaceID,
			Root:              s.Root,
			Mode:              s.Mode,
			Paths:             s.Paths,
			Access:            s.Access,
			RestrictionSource: s.RestrictionSource,
		}
	}
	return p
}

// EncodeApproval is the stored form of an approval.
func EncodeApproval(a authority.Approval) *approvalValue {
	v := &approvalValue{
		FilePolicy:    encodeFilePolicy(a.FilePolicy),
		OwnerID:       a.OwnerID,
		ComputerID:    a.ComputerID,
		Generation:    decimal(a.Generation),
		Workspaces:    make([]workspaceValue, len(a.Workspaces)),
		ExcludedPaths: encodeExclusions(a.ExcludedPaths),
		Capabilities:  a.Capabilities,
		Network:       a.Network,
		Commands:      a.Commands,
		ExpiresAt:     a.ExpiresAt.UnixMilli(),
	}
	for i, w := range a.Workspaces {
		v.Workspaces[i] = workspaceValue{
			WorkspaceID:        w.WorkspaceID,
			Root:               w.Root,
			Access:             w.Access,
			RootIdentity:       rootValue{w.RootIdentity.Device, w.RootIdentity.Inode},
			GitHistoryApproved: w.GitHistoryApproved,
			ShellVerified:      w.ShellVerified,
		}
		if w.GitMetadata != nil {
			v.Workspaces[i].GitMetadata = &gitValue{w.GitMetadata.GitDirectory, w.GitMetadata.CommonDirectory}
		}
	}
	return v
}

func decodeApproval(v *approvalValue) (*authority.Approval, error) {
	if v == nil {
		return nil, nil
	}
	gen, err := counter(v.Generation)
	if err != nil {
		return nil, err
	}
	a := &authority.Approval{
		FilePolicy:    decodeFilePolicy(v.FilePolicy),
		OwnerID:       v.OwnerID,
		ComputerID:    v.ComputerID,
		Generation:    gen,
		Workspaces:    make([]authority.ApprovedWorkspace, len(v.Workspaces)),
		ExcludedPaths: decodeExclusions(v.ExcludedPaths),
		Capabilities:  v.Capabilities,
		Network:       v.Network,
		Commands:      v.Commands,
		ExpiresAt:     time.UnixMilli(v.ExpiresAt),
	}
	for i, w := range v.Workspaces {
		a.Workspaces[i] = authority.ApprovedWorkspace{
			WorkspaceID: w.WorkspaceID,
			Root:        w.Root,
			Access:      w.Access,
			RootIdentity: authority.RootIdentity{
				Device: w.RootIdentity.Device,
				Inode:  w.RootIdentity.Inode,
			},
			GitHistoryApproved: w.GitHistoryApproved,
			ShellVerified:      w.ShellVerified,
		}
		if w.GitMetadata != nil {
			a.Workspaces[i].GitMetadata = &authority.GitMetadata{
				GitDirectory:    w.GitMetadata.GitDirectory,
				CommonDirectory: w.GitMetadata.CommonDirectory,
			}
		}
	}
	return a, nil
}

// EncodeParticipant is the stored form of a participant.
func EncodeParticipant(p authority.Participant, revoked bool) participantValue {
	g := p.Grant
	return participantValue{
		ParticipantID:       p.ParticipantID,
		ParentParticipantID: p.ParentParticipantID,
		Role:                p.Role,
		MutationOwnership:   p.MutationOwnership,
		AuthorityID:         g.AuthorityID,
		OwnerID:             g.OwnerID,
		SessionID:           g.SessionID,
		TaskID:              g.TaskID,
		TaskEpoch:           decimal(g.TaskEpoch),
		ComputerID:          g.ComputerID,
		ComputerGeneration:  decimal(g.ComputerGeneration),
		Policy:              encodePolicy(g.Policy),
		Revoked:             revoked,
	}
}

func stateDocument(b Binding, s State) document {
	d := document{
		Schema:       1,
		ProfileID:    b.ProfileID,
		OwnerID:      b.OwnerID,
		ComputerID:   b.ComputerID,
		Revision:     decimal(s.Revision),
		Generation:   decimal(s.Generation),
		SeenApproval: s.SeenApproval,
		Participants: map[string]participantValue{},
	}
	if s.Approval != nil {
		d.Approval = EncodeApproval(*s.Approval)
	}
	for id, r := range s.Participants {
		d.Participants[id] = EncodeParticipant(r.Value, r.Revoked)
	}
	return d
}
