package publication

import "github.com/legrch/farol/apps/engine/modules/task/domain/task"

// Facts is what one publication says beside its approval: the
// saved settings at one moment, and what was measured of its Codex, which is
// saved nowhere.
type Facts struct {
	Snapshot  []byte
	NowMillis int64
	Controls  *Controls
}

// Source is the derived Task source. Generations and instants
// keep their spelling; the join parses them.
type Source struct {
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
	Followup                                                        *Followup
	// Measured says that this run of the desktop read this executable's schema and
	// found no message proof. Without it a missing one is not known to be lacking.
	Measured           bool
	Message, Interrupt *Control
}

// Followup is the independent follow-up schema witness.
type Followup struct {
	Kind, Protocol, BaseSchemaSHA256, SchemaSHA256 string
}

// Read is the exact saved thread and turn a source may carry.
type Read struct{ ThreadID, TurnID string }
