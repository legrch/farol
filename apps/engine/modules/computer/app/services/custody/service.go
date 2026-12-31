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
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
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
	// Left proves that no client of an earlier core runs. It may wait a bounded
	// time for such a client's end.
	Left func(context.Context) error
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

func (s *Service) answer(ctx context.Context, status Status, code string) Outcome {
	return Outcome{Status: status, Code: code, Document: s.deps.Records.Current(ctx)}
}

func (s *Service) done(ctx context.Context) Outcome { return s.answer(ctx, Done, "") }

func (s *Service) refused(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Refused, code)
}

// passed is the record's own answer as this command's.
func (s *Service) passed(ctx context.Context, recorded connector.Recorded) Outcome {
	return s.answer(ctx, recorded.Status, recorded.Code)
}

// runtimeUnknown is a connector process of unknown outcome.
func runtimeUnknown(record connector.Settings) bool {
	runtime := record.Connector.Runtime
	return runtime != nil && runtime.State == connector.RuntimeUnknown
}

// The owner settles the fence it set whenever it KNOWS the outcome. A
// settlement that itself failed is kept here, in this process only, and retried
// by the next key change; a restart forgets it. It is bound to the exact fenced
// document (generation and the revision the begin step published): any other
// write moves the revision, after which the owner can no longer prove it owns
// the fence. A key file outcome that reading the file back did not settle
// retains nothing and stays fenced. A new key that names the
// fence takes it over, whether anybody retains it or not: see adopt.
type retained struct {
	generation, revision uint64
	// complete settles a stored key; otherwise the fence is only released.
	complete         bool
	digest, tunnelID string
}

func (r *retained) recovery() *Recovery {
	if r == nil {
		return nil
	}
	out := &Recovery{Generation: r.generation, Revision: r.revision}
	if r.complete {
		tunnel := r.tunnelID
		out.TunnelID = &tunnel
	}
	return out
}

// owned is the retained settlement while the document still is the one it was
// made over; one that is not is dropped here. A completion also needs a known
// runtime.
func (s *Service) owned(ctx context.Context) *retained {
	s.mu.lock()
	defer s.mu.unlock()
	held := s.retained
	if held == nil {
		return nil
	}
	if current := s.deps.Records.Current(ctx); current != nil {
		record, err := settings.Held(current)
		if err == nil && record.Connect.OutcomeUnknown && record.Connector.Generation == held.generation &&
			record.Revision == held.revision && (!held.complete || !runtimeUnknown(record)) {
			return held
		}
	}
	s.retained = nil
	return nil
}

// Recovery names the fenced document this owner can still settle. TunnelID is
// the tunnel the stored key was written for, which a retry must repeat; it is
// nil where the recovery only releases the fence.
type Recovery struct {
	Generation, Revision uint64
	TunnelID             *string
}
