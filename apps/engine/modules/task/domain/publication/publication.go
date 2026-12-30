// Package publication holds the facts that one publication join exchanges and
// the rules that join them. All are passive copies; none is authority. It is
// pure: no IO, ambient clock, host qualification or Task admission.
package publication

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Publication is the joined selection metadata. It names no host and no
// scratch directory: a current read binds those.
type Publication struct {
	FullShell, JournalOnly                                          bool
	Binding                                                         task.Binding
	ExecutablePath, ExecutableSHA256, SocketPath, ExpectedCodexHome string
	Protocol, SchemaSHA256, Sandbox, ApprovalPolicy                 string
	GrantedAt, ExpiresAt                                            time.Time
	HostGeneration, ComputerGeneration                              uint64
	GrantHostGeneration, GrantComputerGeneration                    uint64
	VerifiedComputerGeneration                                      uint64
	VerifiedWorkspaceID, Access                                     string
	Followup                                                        *Followup
	// Measured is that of the source.
	Measured           bool
	Message, Interrupt *Control
}
