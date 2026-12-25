package connector

import (
	"encoding/hex"
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// ParseGeneration reads the Settings connector generation an Open names:
// exact decimal text of a positive 64-bit value.
func ParseGeneration(text string) (uint64, bool) {
	generation, err := strconv.ParseUint(text, 10, 64)
	return generation, err == nil && generation != 0
}

// PublicationFence is the activation fence a publication was acknowledged
// under, exactly as strconv reads it: text that is not decimal reads as zero
// and an overflowing value as the largest one.
func PublicationFence(p Publication) uint64 {
	fence, _ := strconv.ParseUint(p.Fence, 10, 64)
	return fence
}

// ParseChallenge reads the verification challenge digest an Open names: the
// hex text of exactly 32 bytes.
func ParseChallenge(text string) ([32]byte, bool) {
	var challenge [32]byte
	value, err := hex.DecodeString(text)
	if err != nil || len(value) != len(challenge) {
		return challenge, false
	}
	copy(challenge[:], value)
	return challenge, true
}

// LaunchPolicy derives the policy one connector participant is admitted
// with from the current approval. Every approved workspace is a subtree; it
// keeps its approved access only when write is composed (the shared mutation
// owner), and is read-only otherwise. List, read, search and verify are kept;
// write needs write; shell and the approved commands need shell, which is
// composed only together with write. The connector never gets network. A
// policy with write gives the participant task mutation ownership.
func LaunchPolicy(approval authority.Approval, write, shell bool) (authority.Policy, authority.Ownership) {
	policy := authority.Policy{FilePolicy: approval.FilePolicy, ExcludedPaths: approval.Clone().ExcludedPaths, Network: authority.NoNetwork,
		Commands: authority.NoCommands, ExpiresAt: approval.ExpiresAt}
	if shell {
		policy.Commands = approval.Commands
	}
	for _, workspace := range approval.Workspaces {
		access := authority.ReadAccess
		if write {
			access = workspace.Access
		}
		policy.Workspaces = append(policy.Workspaces, authority.Scope{WorkspaceID: workspace.WorkspaceID, Root: workspace.Root, Mode: authority.Subtree, Access: access})
	}
	for _, capability := range approval.Capabilities {
		if capability == authority.List || capability == authority.Read || capability == authority.Search || capability == authority.Verify ||
			capability == authority.Write && write || capability == authority.Shell && shell {
			policy.Capabilities = append(policy.Capabilities, capability)
		}
	}
	ownership := authority.NoOwnership
	if slices.Contains(policy.Capabilities, authority.Write) {
		// Existing Computer write-ownership policy, not Task/Chat membership.
		ownership = authority.TaskOwnership
	}
	return policy, ownership
}
