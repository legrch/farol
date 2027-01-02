package document

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Identifier reports a short printable name.
func Identifier(v string, max int) bool {
	if v == "" || len([]rune(v)) > max || !utf8.ValidString(v) {
		return false
	}
	for _, r := range v {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

// ValidBinding reports whether b can name a store.
func ValidBinding(b Binding) bool {
	return Identifier(b.ProfileID, 120) && Identifier(b.OwnerID, 80) && Identifier(b.ComputerID, 120)
}

// Absolute reports a canonical absolute path within the stored limits.
func Absolute(v string) bool {
	if len(v) <= 1 || len(v) > 4096 || !authority.CanonicalPath(v) || !utf8.ValidString(v) {
		return false
	}
	for _, p := range strings.Split(v[1:], "/") {
		if len(p) > 255 {
			return false
		}
		for _, r := range p {
			if r < 32 || r == 127 {
				return false
			}
		}
	}
	return true
}

func expiry(v time.Time) bool {
	ms := v.UnixMilli()
	return ms > 0 && ms <= 9007199254740991 && v.Equal(time.UnixMilli(ms))
}

func source(v authority.Source) bool {
	return v == "" || v == authority.ComputerApprovalSource || v == authority.TaskAdmissionSource || v == authority.TaskGrantSource || v == authority.OwnerRestrictionSource || v == authority.UnknownSource
}

func exclusions(v []authority.Exclusion) bool {
	if len(v) > 32 {
		return false
	}
	for _, e := range v {
		if !Identifier(e.WorkspaceID, 120) || !Absolute(e.Path) || !source(e.RestrictionSource) {
			return false
		}
	}
	return true
}

func permissions(c []authority.Capability, n authority.Network, cmd authority.Commands) bool {
	if len(c) == 0 || len(c) > 7 || !cmd.ValidNetwork(n) {
		return false
	}
	seen := map[authority.Capability]bool{}
	for _, v := range c {
		switch v {
		case authority.List, authority.Read, authority.Search, authority.Verify, authority.Write, authority.Shell:
		default:
			return false
		}
		if seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}

// ValidPolicy reports whether p can be stored.
func ValidPolicy(p authority.Policy) bool {
	if !p.FilePolicy.Valid() || len(p.Workspaces) > 32 || !exclusions(p.ExcludedPaths) || !expiry(p.ExpiresAt) {
		return false
	}
	if len(p.Workspaces) == 0 {
		return p.NoAccess() || p.WithoutFolders()
	}
	if !permissions(p.Capabilities, p.Network, p.Commands) {
		return false
	}
	seen := map[string]bool{}
	for _, s := range p.Workspaces {
		if !Identifier(s.WorkspaceID, 120) || seen[s.WorkspaceID] || !Absolute(s.Root) || (s.Access != authority.ReadAccess && s.Access != authority.WriteAccess) || !source(s.RestrictionSource) {
			return false
		}
		seen[s.WorkspaceID] = true
		switch s.Mode {
		case authority.Subtree:
			if len(s.Paths) != 0 {
				return false
			}
		case authority.Exact:
			if len(s.Paths) == 0 || len(s.Paths) > 500 {
				return false
			}
			for _, p := range s.Paths {
				if !Absolute(p) || !authority.Within(s.Root, p) {
					return false
				}
			}
		default:
			return false
		}
	}
	_, err := authority.Narrow(authority.Grant{Policy: p}, authority.Narrowing{
		Workspaces:    p.Workspaces,
		ExcludedPaths: p.ExcludedPaths,
		Capabilities:  p.Capabilities,
		Network:       p.Network,
		Commands:      p.Commands,
	})
	return err == nil
}

// ValidApproval reports whether a can be stored for b.
func ValidApproval(a authority.Approval, b Binding) bool {
	if !a.FilePolicy.Valid() || a.OwnerID != b.OwnerID || a.ComputerID != b.ComputerID || len(a.Workspaces) > 32 || !exclusions(a.ExcludedPaths) || !expiry(a.ExpiresAt) {
		return false
	}
	if len(a.Workspaces) == 0 {
		return a.Generation > 0 && (a.NoAccess() || a.WithoutFolders())
	}
	if !permissions(a.Capabilities, a.Network, a.Commands) {
		return false
	}
	seen := map[string]bool{}
	for _, w := range a.Workspaces {
		if !Identifier(w.WorkspaceID, 120) || seen[w.WorkspaceID] || !Absolute(w.Root) || (w.Access != authority.ReadAccess && w.Access != authority.WriteAccess) {
			return false
		}
		seen[w.WorkspaceID] = true
		for _, v := range []string{w.RootIdentity.Device, w.RootIdentity.Inode} {
			if _, err := counter(v); err != nil {
				return false
			}
		}
		if w.GitMetadata != nil && (!Absolute(w.GitMetadata.GitDirectory) || !Absolute(w.GitMetadata.CommonDirectory)) {
			return false
		}
	}
	// Reuse the existing domain check for exclusion and approval scope validity.
	scopes := make([]authority.Scope, len(a.Workspaces))
	for i, w := range a.Workspaces {
		scopes[i] = authority.Scope{
			WorkspaceID: w.WorkspaceID,
			Root:        w.Root,
			Mode:        authority.Subtree,
			Access:      w.Access,
		}
	}
	_, err := authority.Derive(a, authority.Admission{
		Identity: authority.Identity{
			OwnerID:   b.OwnerID,
			SessionID: "validation",
			TaskID:    "validation",
		},
		AuthorityID:        "validation",
		ComputerID:         b.ComputerID,
		ComputerGeneration: a.Generation,
		Policy: authority.Policy{
			FilePolicy:    a.FilePolicy,
			Workspaces:    scopes,
			ExcludedPaths: a.ExcludedPaths,
			Capabilities:  a.Capabilities,
			Network:       a.Network,
			Commands:      a.Commands,
			ExpiresAt:     a.ExpiresAt,
		},
	}, time.UnixMilli(1))
	return err == nil
}

func validParticipant(p authority.Participant, b Binding) bool {
	g := p.Grant
	if !Identifier(p.ParticipantID, 120) || (p.ParentParticipantID != "" && !Identifier(p.ParentParticipantID, 120)) || g.OwnerID != b.OwnerID || g.ComputerID != b.ComputerID || !Identifier(g.SessionID, 120) || !Identifier(g.TaskID, 120) || !Identifier(g.AuthorityID, 120) || !ValidPolicy(g.Policy) {
		return false
	}
	_, err := authority.Create(g, authority.ParticipantAdmission{
		ParticipantID:     p.ParticipantID,
		Role:              p.Role,
		MutationOwnership: p.MutationOwnership,
	})
	return err == nil
}
