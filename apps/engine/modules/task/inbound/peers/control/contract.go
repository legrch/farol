// Package control publishes the coding-task values that trusted consumers carry:
// a selected binding, its reference and lifecycle. It owns no journal, provider or
// lifecycle.
package control

type Provider string

const (
	Codex  Provider = "codex"
	Claude Provider = "claude"
)

type Lifecycle string

const (
	Unknown     Lifecycle = "outcome_unknown"
	Running     Lifecycle = "running"
	Completed   Lifecycle = "completed"
	Failed      Lifecycle = "failed"
	Interrupted Lifecycle = "interrupted"
	NeedsInput  Lifecycle = "needs_input"
	Refused     Lifecycle = "refused"
)

type Root struct{ Path, Device, Inode, GitCommonDirectory string }
type Binding struct {
	Provider                                  Provider
	ProfileID, HostID, ProjectID, WorkspaceID string
	Project, Writer                           Root
	ModelAlias, Model, Effort, ConfigDigest   string
}
type Reference struct{ SessionID, ThreadID, TurnID, InvocationID string }
