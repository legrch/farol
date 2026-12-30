// Package custody owns the connector's control plane key and its change behind
// a fence in the settings document. Every answer is done, refused (provably
// nothing was written) or unknown, and unknown is never retried by itself.
//
// A key change first asks the authority's owner for its reservation, which is
// only tried and never waited for, and keeps it through the change. One gate
// admits one change of this service at a time. The order of the locks is: that
// reservation, this gate, then the settings owner's turn (inside one change of
// the record), then mu, then the settings owner's own snapshot lock. The settings
// owner does not call into this service, under its turn or anywhere else;
// whoever wires them must keep it so. Recovery takes mu alone, so it answers
// while a change is under way.
package custody

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Status is what became of one command.
type Status = connector.RecordStatus

const (
	Done    = connector.RecordDone
	Refused = connector.RecordRefused
	Unknown = connector.RecordUnknown
)

// The codes of the answers, as the desktop has always spelled them.
const (
	codeInput       = "SETTINGS_INPUT_INVALID"
	codeUnavailable = "SETTINGS_UNAVAILABLE"
	codeWrite       = "SETTINGS_WRITE_FAILED"
	codeRuntime     = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	codeStale       = "CONNECTOR_RECOVERY_STALE"
	codeRunning     = "CONNECTOR_STOP_REQUIRED"
	codeBusy        = "CONNECTOR_ALREADY_RUNNING"
	codeTask        = "CHATGPT_TASK_IN_PROGRESS"
	codeRequired    = "CONNECTOR_CREDENTIAL_REQUIRED"
	codeStore       = "CONNECTOR_CREDENTIAL_STORE_FAILED"
	codeCredential  = "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN"
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() { g <- struct{}{} }

func (g gate) unlock() { <-g }

// Outcome is the answer to one command, with the document as it then stands.
type Outcome struct {
	Status   Status
	Code     string
	Document *document.Object
}

// Dependencies are the owners around the key.
type Dependencies struct {
	Authority capability.KeyReservation
	Records   capability.ConnectorRecords
	Keys      repo.CredentialFile
	Process   capability.ConnectorProcess
}

// Service is the one owner of the connector key.
type Service struct {
	deps Dependencies
	// turn admits one command at a time.
	turn gate
	// mu guards retained, which Recovery reads beside a command.
	mu       gate
	retained *retained
}

// New composes the owner. Nothing is read or written.
func New(deps Dependencies) *Service {
	return &Service{deps: deps, turn: make(gate, 1), mu: make(gate, 1)}
}
