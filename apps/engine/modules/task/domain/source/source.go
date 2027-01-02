// Package source derives the saved Codex Task source from the facts of one
// Settings snapshot and judges the witnesses those facts carry. It is pure: no
// authority, IO, ambient clock or execution.
package source

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// MaxSafe bounds every clock and generation of saved evidence.
const MaxSafe int64 = 9007199254740991

// Saved is what one parsed snapshot says of the source.
type Saved struct {
	HostGeneration     string
	Route              map[string]any
	Host               map[string]any
	ComputerGeneration string
	Workspaces         []Workspace
	Verified           any
}

// Workspace is one saved workspace.
type Workspace struct {
	WorkspaceID        string
	Root               string
	Access             string
	RootIdentity       any
	GitMetadata        any
	ExcludedPaths      []string
	GitHistoryApproved *bool
}

type CodexSource struct {
	ProjectID                  string
	WorkspaceID                string
	Project                    task.Root
	Writer                     task.Root
	ModelAlias                 string
	Model                      string
	Effort                     *string
	ConfigDigest               string
	ExecutablePath             string
	ExecutableSHA256           string
	Protocol                   string
	BaseSchemaSHA256           string
	HandoffSchemaSHA256        string
	Followup                   *publication.Control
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
