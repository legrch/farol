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
	FullShell                  bool
	JournalOnly                bool
	Binding                    task.Binding
	ExecutablePath             string
	ExecutableSHA256           string
	SocketPath                 string
	ExpectedCodexHome          string
	Protocol                   string
	SchemaSHA256               string
	Sandbox                    string
	ApprovalPolicy             string
	GrantedAt                  time.Time
	ExpiresAt                  time.Time
	HostGeneration             uint64
	ComputerGeneration         uint64
	GrantHostGeneration        uint64
	GrantComputerGeneration    uint64
	VerifiedComputerGeneration uint64
	VerifiedWorkspaceID        string
	Access                     string
	Followup                   *Control
	// Measured is that of the source.
	Measured  bool
	Message   *Control
	Interrupt *Control
}
