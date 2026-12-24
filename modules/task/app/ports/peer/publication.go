package peer

import (
	"time"

	"github.com/legrch/farol/modules/task/domain/task"
)

// The values of one publication join: the Task source the desktop transports,
// the approval the Computer owner granted and the metadata the two agree on.
// All are passive copies; none is authority.

// TaskPublicationSource is the transported Task source. Generations and
// instants keep their wire spelling; the join parses them.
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
	// Control says that the owner approved the route for changing tasks too.
	Control  bool
	Followup *TaskPublicationFollowup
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
	// Control and Measured are those of the source.
	Control            bool
	Measured           bool
	Message, Interrupt *TaskPublicationControl
}
