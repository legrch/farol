package peer

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The values of one publication join: the facts a publication says of the saved
// settings, the Task source derived from them, the approval the Computer owner
// granted and the metadata the two agree on. All are passive copies; none is
// authority.

// TaskPublicationFacts is what one publication says beside its approval: the
// saved settings at one moment, and what was measured of its Codex, which is
// saved nowhere.
type TaskPublicationFacts struct {
	Snapshot  []byte
	NowMillis int64
	Controls  *TaskPublicationControls
}

// TaskPublicationControls is one measurement of an executable. One that proves
// neither control still says that this file was asked.
type TaskPublicationControls struct {
	ExecutableSHA256   string
	Message, Interrupt *TaskPublicationControl
	// MessageLacking says that this executable lacks what a message needs.
	MessageLacking bool
}

// TaskPublicationSource is the derived Task source. Generations and instants
// keep their spelling; the join parses them.
type TaskPublicationSource struct {
	ProjectID, WorkspaceID                                          string
	Project, Writer                                                 task.Root
	ModelAlias, Model, Effort, ConfigDigest                         string
	ExecutablePath, ExecutableSHA256, SocketPath, ExpectedCodexHome string
	Protocol, BaseSchemaSHA256, HandoffSchemaSHA256                 string
	Sandbox, ApprovalPolicy                                         string
	GrantedAt, ExpiresAt                                            string
	HostGeneration, ComputerGeneration                              string
	GrantHostGeneration, GrantComputerGeneration                    string
	VerifiedWorkspaceID, VerifiedComputerGeneration, Access         string
	ProjectBoundCreateStatus                                        bool
	Followup                                                        *TaskPublicationFollowup
	// Measured says that this run of the desktop read this executable's schema and
	// found no message proof. Without it a missing one is not known to be lacking.
	Measured           bool
	Message, Interrupt *TaskPublicationControl
}

// TaskPublicationFollowup is the independent follow-up schema witness.
type TaskPublicationFollowup struct {
	Kind, Protocol, BaseSchemaSHA256, SchemaSHA256 string
}

// TaskPublicationControl is the independent schema witness of one further
// control, measured by this run of the desktop and saved nowhere.
type TaskPublicationControl struct {
	Kind, Protocol, BaseSchemaSHA256, SchemaSHA256 string
}

// TaskPublicationRead is the exact saved thread and turn a source may carry.
type TaskPublicationRead struct{ ThreadID, TurnID string }

// TaskGrant is the part of a Computer approval a Task source is joined with.
type TaskGrant struct {
	Generation uint64
	ExpiresAt  time.Time
	Workspaces []TaskGrantWorkspace
	// Excluded names each workspace that carries an excluded path.
	Excluded []string
}

// TaskGrantWorkspace is one approved workspace. GitCommonDirectory is empty
// without approved Git metadata.
type TaskGrantWorkspace struct {
	WorkspaceID, Root, Access, GitCommonDirectory string
	HistoryApproved                               bool
}

// TaskPublication is the joined selection metadata. It names no host and no
// scratch directory: a current read binds those.
type TaskPublication struct {
	Binding                                                         task.Binding
	ExecutablePath, ExecutableSHA256, SocketPath, ExpectedCodexHome string
	Protocol, SchemaSHA256, Sandbox, ApprovalPolicy                 string
	GrantedAt, ExpiresAt                                            time.Time
	HostGeneration, ComputerGeneration                              uint64
	GrantHostGeneration, GrantComputerGeneration                    uint64
	VerifiedComputerGeneration                                      uint64
	VerifiedWorkspaceID, Access                                     string
	Followup                                                        *TaskPublicationFollowup
	// Measured is that of the source.
	Measured           bool
	Message, Interrupt *TaskPublicationControl
}
