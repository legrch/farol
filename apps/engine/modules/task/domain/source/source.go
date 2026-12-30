// Package source derives the saved Codex Task source from the facts of one
// Settings snapshot and judges the witnesses those facts carry. It is pure: no
// authority, IO, ambient clock or execution.
package source

// MaxSafe bounds every clock and generation of saved evidence.
const MaxSafe int64 = 9007199254740991

// Saved is what one parsed snapshot says of the source.
type Saved struct {
	HostGeneration     string
	Route, Host        map[string]any
	ComputerGeneration string
	Workspaces         []Workspace
	Verified           any
	Reachable          string
	OutcomeUnknown     bool
}

// Workspace is one saved workspace.
type Workspace struct {
	WorkspaceID, Root, Access string
	RootIdentity, GitMetadata any
	ExcludedPaths             []string
	GitHistoryApproved        *bool
}

type Root struct {
	Path               string
	Device             string
	Inode              string
	GitCommonDirectory string
}

type Followup struct {
	Kind             string
	Protocol         string
	BaseSchemaSHA256 string
	SchemaSHA256     string
}

type CodexSource struct {
	ProjectID                  string
	WorkspaceID                string
	Project                    Root
	Writer                     Root
	ModelAlias                 string
	Model                      string
	Effort                     *string
	ConfigDigest               string
	ExecutablePath             string
	ExecutableSHA256           string
	Protocol                   string
	BaseSchemaSHA256           string
	HandoffSchemaSHA256        string
	Followup                   *Followup
	SocketPath                 string
	ExpectedCodexHome          string
	Sandbox                    string
	ApprovalPolicy             string
	GrantedAt                  string
	ExpiresAt                  string
	HostGeneration             string
	ComputerGeneration         string
	GrantHostGeneration        string
	GrantComputerGeneration    string
	VerifiedWorkspaceID        string
	VerifiedComputerGeneration string
	Access                     string
	ProjectBoundCreateStatus   bool
}

type ReadReference struct {
	ThreadID string
	TurnID   string
}
