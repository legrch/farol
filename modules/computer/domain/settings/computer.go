// Package settings holds the owner's saved Computer choices as plain values and
// the rules that change them. It reads and writes no settings file: a caller
// passes the saved facts in and applies what comes back.
package settings

import "github.com/legrch/farol/modules/computer/domain/authority"

// Computer is what the owner saved about this Computer.
type Computer struct {
	ComputerID string
	Generation uint64
	Commands   authority.Commands
	FilePolicy authority.FilePolicy
	Workspaces []Workspace
}

// Workspace is one saved folder. A nil RootIdentity means it was saved before
// identities were recorded, so nothing may be granted for it yet.
type Workspace struct {
	WorkspaceID, Root string
	Access            authority.Access
	ExcludedPaths     []string
	RootIdentity      *authority.RootIdentity
	GitMetadata       *authority.GitMetadata
	// GitHistoryApproved is nil when the settings say neither yes nor no.
	GitHistoryApproved *bool
	AccessCheck        *AccessCheck
}

// AccessCheck is the evidence of the last folder check. It grants nothing alone.
type AccessCheck struct {
	ComputerGeneration uint64
	BuildID            string
	RootIdentity       authority.RootIdentity
}

// Reachability is what the last observation of a setup step found.
type Reachability string

const (
	ReachUnknown Reachability = "unknown"
	Reachable    Reachability = "reachable"
	Unreachable  Reachability = "unreachable"
)

// Readiness is the saved state of the Computer setup step.
type Readiness struct {
	Reachable      Reachability
	OutcomeUnknown bool
	Verified       *Verification
}

// Verification names what the Computer step last verified.
type Verification struct {
	ConfigRevision uint64
	BuildID        string
}
