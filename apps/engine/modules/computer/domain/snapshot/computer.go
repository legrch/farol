// Package snapshot holds what the owner saved about Computer as plain values. A
// caller reads them from its settings; nothing here reads or writes a file.
package snapshot

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// Computer is what the owner saved about this Computer.
type Computer struct {
	ComputerID string
	Generation uint64
	Name       string
	Commands   authority.Commands
	FilePolicy authority.FilePolicy
	Workspaces []Workspace
}

// Workspace is one saved folder. A nil RootIdentity means it was saved before
// identities were recorded, so nothing may be granted for it yet.
type Workspace struct {
	WorkspaceID, Root string
	Label             string
	Access            authority.Access
	ExcludedPaths     []string
	RootIdentity      *authority.RootIdentity
	GitMetadata       *authority.GitMetadata
	// GitHistoryApproved is nil when the settings say neither yes nor no.
	GitHistoryApproved *bool
	AccessCheck        *AccessCheck
}

// AccessCheck is the evidence of the last folder check. It grants nothing alone.
// An empty CheckID means none was issued.
type AccessCheck struct {
	CheckID            string
	ComputerGeneration uint64
	BuildID            string
	VerifiedAt         string
	RootIdentity       authority.RootIdentity
	WritableByOthers   bool
}

// Reachability is what the last observation of a setup step found.
type Reachability string

const (
	ReachUnknown Reachability = "unknown"
	Reachable    Reachability = "reachable"
	Unreachable  Reachability = "unreachable"
)

// Readiness is the saved state of the Computer setup step. OutcomeUnknown says
// a file effect may have happened and has not been inspected.
type Readiness struct {
	Configured     bool
	Reachable      Reachability
	Verified       *Verification
	NeedsAction    *string
	Unavailable    *string
	OutcomeUnknown bool
}

// Verification names what the Computer step last verified.
type Verification struct {
	Profile           string  `json:"profile"`
	ConfigRevision    uint64  `json:"configRevision"`
	WorkspaceID       *string `json:"workspaceId"`
	RuntimeGeneration string  `json:"runtimeGeneration"`
	BuildID           string  `json:"buildId"`
	Protocol          string  `json:"protocol"`
	VerifiedAt        string  `json:"verifiedAt"`
}
