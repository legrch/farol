// Package custody owns the connector's control plane key: its change behind
// a fence in the settings document, the single-use claim of an app verification
// and the recording of its proof. Every answer is done, refused (provably
// nothing was written or sent) or unknown, and unknown is never retried by
// itself.
//
// A key change first asks the authority's owner for its reservation, which is
// only tried and never waited for, and keeps it through the change. One gate
// admits one change of this service at a time. The order of the locks is: that
// reservation, this gate, then at most one of the settings owner's turn (inside one
// change of the record) or the connector session's admission (inside one proof
// read), then mu, then the settings owner's own snapshot lock. Neither the
// settings owner nor the connector session calls into this service, under
// their turn or anywhere else; whoever wires them must keep it so. Recovery
// takes mu alone, so it answers while a change is under way. The wait for the
// proof of a check holds none of these.
package custody

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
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
	codeAttempted   = "CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED"
	codeChanged     = "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
	codeUnreadable  = "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE"
	codeUnsettled   = "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
	codeTarget      = "CONNECTOR_APP_TARGET_REQUIRED"
	codeNotReady    = "CONNECTOR_APP_VERIFICATION_NOT_READY"
	codeSeparate    = "CONNECTOR_SEPARATE_APP_SCOPE_INVALID"
	codeInvalid     = "CONNECTOR_ATTACHMENT_INVALID"
	codeAbsent      = "CONNECTOR_ATTACHMENT_NOT_FOUND"
	codeChallenge   = "CONNECTOR_CHALLENGE_UNAVAILABLE"
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// enter takes the lock unless ctx ends first, and says whether it did.
func (g gate) enter(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case g <- struct{}{}:
	}
	if ctx.Err() != nil {
		g.unlock()
		return false
	}
	return true
}

// Outcome is the answer to one command, with the document as it then stands.
type Outcome struct {
	Status   Status
	Code     string
	Document *document.Object
}

// Dependencies are the owners around the key and the claim.
type Dependencies struct {
	Authority capability.KeyReservation
	Records   capability.ConnectorRecords
	Keys      repo.CredentialFile
	Claims    repo.VerificationClaims
	Process   capability.ConnectorProcess
	Proofs    capability.VerificationProofs
	// Slot is the connector's one operation, which a claim of a Send and a
	// record of its proof take for as long as they last; without one nothing is
	// claimed.
	Slot capability.CheckSlot
	// BuildID is the build this process is.
	BuildID string
	Now     func() time.Time
	// Timers bound and pace the wait for the proof of a check.
	Timers client.Timers
	// NewID names a separately authorized attempt.
	NewID func() string
}

// Service is the one owner of the connector key and the app verification.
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

func (s *Service) answer(ctx context.Context, status Status, code string) Outcome {
	return Outcome{Status: status, Code: code, Document: s.deps.Records.Current(ctx)}
}

// checking claims the slot for one command of a check, one that spends its
// challenge where sends says so.
func (s *Service) checking(sends bool) (func(), bool) {
	switch {
	case s.deps.Slot == nil:
		return func() {}, true
	case sends:
		return s.deps.Slot.Send()
	}
	return s.deps.Slot.Check()
}

func (s *Service) done(ctx context.Context) Outcome { return s.answer(ctx, Done, "") }

func (s *Service) refused(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Refused, code)
}

func (s *Service) unknown(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Unknown, code)
}

// passed is the record's own answer as this command's.
func (s *Service) passed(ctx context.Context, recorded connector.Recorded) Outcome {
	return s.answer(ctx, recorded.Status, recorded.Code)
}
