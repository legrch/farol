package process

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// The connector process operations: Start, Read, Cancel, Audit and Drain of
// the shell commands a live connector runs. Connector is their root type;
// the per-operation engine is Service, which every attempt owns one of.
// Connector holds no state of its own: every attempt lives on the shared
// operation ledger, reached through repo.Ledger, and composition may build
// a Connector per call.

// Reservations is the SAME mutation repository's process reservation. There
// is no separate process journal, positive admission cache or handle
// registry.
type Reservations interface {
	ConnectorProcessReservation(ConnectorReservationScope) (Reservation, error)
}

// StoredResults loads the original terminal result a connector process
// published, for a cold read.
type StoredResults interface {
	LoadProcessTerminal(context.Context, mutation.Identity) (*TerminalResult, error)
}

// StoredOutput reads back chosen chunks of the result published with the given
// digest, one slice each, for a command whose facts and chunk digests are still
// held. Those prove the bytes, so a store whose writer is fenced still answers.
type StoredOutput interface {
	LoadProcessOutput(context.Context, mutation.Identity, string, []OutputChunk) ([][]byte, error)
}

// Publisher durably publishes one original terminal result and returns its
// lowercase hex digest.
type Publisher interface {
	PublishProcessTerminal(context.Context, TerminalResult) (string, error)
}

// Selection is a trusted, already qualified producer for one Start. It
// consumes the SAME admitted lease, may inspect native inputs and must not
// reserve, spawn or signal. It returns a fixed physical workspace observer,
// never a body-selected lookup.
type Selection func(context.Context, Execution) (Prepared, ObservationWorkspace, error)

// ConnectorDependencies are the ports of the connector process operations.
// A missing Ledger, Clock or Valid makes every operation refuse; a missing
// repository port refuses only the operation that needs it.
type ConnectorDependencies struct {
	// Ledger is the root's operation ledger for process attempts.
	Ledger repo.Ledger[*Attempt]
	// Claim claims an operation ID in the root's one claim set. It is never
	// called with the ledger Gate held.
	Claim func(string) error
	// OwnerID, ComputerID and ProfileID are the root's identity.
	OwnerID, ComputerID, ProfileID string
	Reservations                   Reservations
	Results                        StoredResults
	// Outputs reads released output back; without it none is released.
	Outputs   StoredOutput
	Publisher Publisher
	// Observe selects the fixed physical workspace observer of an original
	// seal, for a cold read.
	Observe func(Seal) (ObservationWorkspace, error)
	Clock   port.Clock
	Timers  client.Timers
	// Gate returns a new, unshared Gate for one engine.
	Gate func() Gate
	// Lifetime is the backend lifetime: collection and publication of an
	// original child outlive every request.
	Lifetime context.Context
	// Filter projects audit text; nil makes audit text unavailable.
	Filter AuditScalarFilter
	// Codec measures audit details; nil withholds every text.
	Codec client.AuditCodec
	// Slots bounds the audit workers shared by command and terminal
	// projection.
	Slots chan struct{}
	// Valid accepts an operation or handle identifier.
	Valid func(string) bool
	// Retirement is the refusal a failed drain leaves on the ledger.
	Retirement func() error
}

// Connector is the connector process operations over one root's ledger.
type Connector struct{ d ConnectorDependencies }

// NewConnector returns the operations over d.
func NewConnector(d ConnectorDependencies) *Connector { return &Connector{d: d} }

// Run is the self-test run an operation belongs to; temporary until P10.
// It never weakens ordinary connector admission or grants process authority.
type Run struct {
	// Workspace is the run's one workspace.
	Workspace string
	// Owns reports, with the ledger Gate held, whether the run owns
	// admission now.
	Owns func() bool
	// Owner is the run the ledger record keeps.
	Owner *repo.RunToken
}

// Attempt is one original connector process operation: the slot that
// started it, its engine, collection, publication, cancellation and audit.
// The ledger Gate guards every field except the audit fields, which the
// attempt's own audit locks guard.
type Attempt struct {
	owner            capability.Slot
	generation       uint64
	origin           ConnectorReservationScope
	service          *Service
	workspace        ObservationWorkspace
	capturing        bool
	publishAttempted bool
	result           *TerminalResult
	publication      string
	publicationDone  chan struct{}
	cancelling       bool
	cancelUnknown    bool
	cancelDone       chan struct{}
	collectionDone   chan struct{}
	collectionErr    error
	auditCommand     AuditCommand
	// released: the output is in the store only. result then holds the facts
	// without it, and service is gone.
	released *released
	// earlier: the operation was recorded before this attempt, which therefore
	// owns no child.
	earlier bool
	// auditOnce and auditLock are one-slot locks: the first projects the
	// audit details once, the second guards the four fields after it.
	auditOnce      chan struct{}
	auditStarted   bool
	auditDone      chan struct{}
	auditLock      chan struct{}
	auditFinal     bool
	auditDetails   AuditDetails
	auditAvailable bool
}

func newAttempt(owner capability.Slot, generation uint64, command AuditCommand) *Attempt {
	return &Attempt{owner: owner, generation: generation, collectionDone: make(chan struct{}), auditCommand: command,
		auditOnce: make(chan struct{}, 1), auditLock: make(chan struct{}, 1), auditDone: make(chan struct{})}
}

// original is the operation's attempt as the owner of a child, and whether
// this root owns the operation at all. The caller holds the ledger Gate.
func original(held repo.LedgerHeld[*Attempt], operation string) (*Attempt, bool) {
	if held.Entry(operation).Earlier {
		return nil, false
	}
	return held.Attempt(operation)
}

// Read accessors; the caller holds the ledger Gate.

// Earlier reports that the journal held the operation before this attempt.
func (p *Attempt) Earlier() bool { return p != nil && p.earlier }

// Generation is the Computer generation the attempt was admitted under.
func (p *Attempt) Generation() uint64 { return p.generation }

// CollectionDone is closed once the original child's collection ended.
func (p *Attempt) CollectionDone() <-chan struct{} { return p.collectionDone }

// CollectionErr is the collection's uncertainty, if any.
func (p *Attempt) CollectionErr() error { return p.collectionErr }

// CancelUnknown reports an uncertain cancellation.
func (p *Attempt) CancelUnknown() bool { return p.cancelUnknown }

// Publication is the acknowledged digest of the published result.
func (p *Attempt) Publication() string { return p.publication }

// Result is the retained original terminal result, if captured.
func (p *Attempt) Result() *TerminalResult { return p.result }

// HasService reports that the attempt's engine was constructed.
func (p *Attempt) HasService() bool { return p.service != nil || p.released != nil }

// Process is the attempt as the ledger's rules read it. Settlement is
// qualified retained state, never a lack of telemetry.
func (p *Attempt) Process() ledger.Process {
	facts := ledger.Process{Result: p.result != nil, Service: p.HasService(), Published: p.publication != "",
		CollectionFailed: p.collectionErr != nil, CancelUnknown: p.cancelUnknown, Released: p.released != nil}
	if p.collectionDone != nil {
		facts.Collection = p.collectionDone
	}
	if r := p.result; r != nil {
		facts.GroupConfirmed = r.Observation.GroupCleanup == CleanupConfirmed
		facts.DescendantConfirmed = r.Observation.DescendantCleanup == CleanupConfirmed
		facts.Write = r.Intent.Seal.Write
	}
	if p.cancelUnknown || p.collectionErr != nil || p.publishAttempted && p.publication == "" || p.collectionDone == nil {
		facts.Unknown = true
		return facts
	}
	collecting := false
	select {
	case <-p.collectionDone:
	default:
		collecting = true
	}
	facts.Busy = p.cancelling || p.capturing || collecting
	return facts
}

// engine maps one engine call's error as the process contract does, as a
// process Failure: an authority refusal keeps its closed code as a refusal.
func engine(err error) error {
	if denied, ok := Boundary(err).(*authority.Failure); ok {
		return &Failure{Code: denied.Code}
	}
	return Boundary(err)
}

func refuse(code string) error { return &Failure{Code: code} }
func uncertain() error         { return &Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true} }

// ready reports the operations' own ports.
func (c *Connector) ready() bool {
	return c != nil && c.d.Ledger != nil && c.d.Claim != nil && c.d.Clock != nil && c.d.Timers != nil && c.d.Gate != nil && c.d.Valid != nil
}

// slot reports a ready slot of this root.
func (c *Connector) slot(slot capability.Slot) bool {
	return c.ready() && slot != nil && slot.Ready() && slot.Host().ProfileID == c.d.ProfileID
}

func (c *Connector) valid(id string) bool { return c != nil && c.d.Valid != nil && c.d.Valid(id) }

// Boundary maps an error of one engine call exactly as the process contract
// does: a process Failure and an authority refusal with a closed code keep
// their meaning, and anything else is an unknown, unavailable process.
func Boundary(err error) error {
	var local *Failure
	var native *authority.Failure
	if errors.As(err, &local) {
		return local
	}
	if errors.As(err, &native) && ValidCode(native.Code) {
		return native
	}
	return &Failure{Code: "PROCESS_UNAVAILABLE", Unknown: true}
}

// ValidCode accepts a closed public code: upper-case letters, then letters,
// digits and underscores, at most 120 bytes.
func ValidCode(value string) bool {
	if len(value) < 1 || len(value) > 120 {
		return false
	}
	for i, ch := range value {
		if !(ch >= 'A' && ch <= 'Z' || i > 0 && (ch >= '0' && ch <= '9' || ch == '_')) {
			return false
		}
	}
	return true
}

// SelectShell answers a producer's refusals in the terms of this service, which
// refusal gives. Without a producer there is none.
func SelectShell(selectLaunch capability.ShellSelection, refusal func(error) error) capability.ShellSelection {
	if selectLaunch == nil {
		return nil
	}
	return func(ctx context.Context, lease capability.Execution, in client.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		prepared, workspace, err := selectLaunch(ctx, lease, in)
		return prepared, workspace, refusal(err)
	}
}
