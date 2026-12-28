package process

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Records is the part of the root's operation ledger its commands use.
type Records interface {
	Processes() (repo.Ledger[*Attempt], error)
}

// Writer is the root's mutation owner as its commands use it now. The zero
// value is a composition without one.
type Writer struct {
	Records Records
	// Repository also serves whichever of this service's journal ports it
	// implements.
	Repository repo.MutationRepository
}

// WriterOf is a mutation owner as the composing root reads it. The zero records
// stay absent, so that every operation refuses them.
func WriterOf[R interface {
	comparable
	Records
}](records R, repository repo.MutationRepository) Writer {
	var none R
	if records == none {
		return Writer{}
	}
	return Writer{Records: records, Repository: repository}
}

var errNoView = errors.New("the ledger of the commands has no view")

// view is the ledger of the commands, nil without an owner. An owner whose
// ledger cannot be read, or that answers without one, may still hold attempts.
func (w Writer) view() (repo.Ledger[*Attempt], error) {
	if w.Records == nil {
		return nil, nil
	}
	view, err := w.Records.Processes()
	if err == nil && view == nil {
		return nil, errNoView
	}
	return view, err
}

// Root is the owner of the commands over what one root holds. It answers the
// operations log for how a command ended, and the owners that stop the
// connector for whether every command has. A function is read when it is
// called.
type Root struct {
	Writer   func() Writer
	Identity func() client.ConnectorIdentity
	Claim    func(string) error
	// Observe selects the physical workspace observer of one original seal.
	Observe func(Seal) (ObservationWorkspace, error)
	Clock   func() port.Clock
	Timers  client.Timers
	Gate    func() Gate
	// Lifetime is the backend lifetime. No end is read after it.
	Lifetime context.Context
	Filter   AuditScalarFilter
	Codec    client.AuditCodec
	Slots    chan struct{}
	Valid    func(string) bool
	// Retirement is the refusal a failed drain leaves on the ledger.
	Retirement  func() error
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

var _ peer.ProcessEnds = Root{}

func (r Root) writer() Writer {
	if r.Writer == nil {
		return Writer{}
	}
	return r.Writer()
}

// Connector is the connector process operations over the root's current state.
// Without a ledger the operations refuse, and a drain has nothing to do. A
// ledger of another root still answers for the attempts it holds.
func (r Root) Connector() *Connector {
	connector, _ := r.read()
	return connector
}

// read is the operations over one read of the ledger. Its error says that an
// owner has a ledger nobody can read; the operations then refuse.
func (r Root) read() (*Connector, error) {
	w := r.writer()
	view, err := w.view()
	return NewConnector(r.dependencies(w, view)), err
}

func (r Root) dependencies(w Writer, view repo.Ledger[*Attempt]) ConnectorDependencies {
	if view == nil {
		return ConnectorDependencies{Valid: r.Valid}
	}
	reservations, _ := w.Repository.(Reservations)
	results, _ := w.Repository.(StoredResults)
	publisher, _ := w.Repository.(Publisher)
	outputs, _ := w.Repository.(StoredOutput)
	id := r.Identity()
	return ConnectorDependencies{Ledger: view, Claim: r.Claim,
		OwnerID: id.OwnerID, ComputerID: id.ComputerID, ProfileID: id.ProfileID,
		Reservations: reservations, Results: results, Outputs: outputs, Publisher: publisher, Observe: r.Observe,
		Clock: r.Clock(), Timers: r.Timers, Gate: r.Gate,
		Lifetime: r.Lifetime, Filter: r.Filter, Codec: r.Codec, Slots: r.Slots, Valid: r.Valid, Retirement: r.Retirement}
}

// DrainProcesses drains the connector process operations for a native
// retirement. Without a mutation owner there is nothing to drain; an owner
// whose ledger cannot be read may still hold attempts, so it is unknown.
func (r Root) DrainProcesses(ctx context.Context) error {
	connector, err := r.read()
	if err != nil {
		return r.Retirement()
	}
	_, err = connector.Drain(ctx, DrainCommand{})
	return err
}

// CommandsEnded reports whether every command of the connector has ended, and
// waits for it within the given time. Commands that nobody can count have not.
func (r Root) CommandsEnded(ctx context.Context, within time.Duration) bool {
	connector, err := r.read()
	if err != nil {
		return false
	}
	bounded, done := r.WithTimeout(ctx, within)
	defer done()
	ended, err := connector.Ended(bounded, EndedQuery{Wait: within > 0})
	return err == nil && ended.Ended
}

// ProcessEnd is how one process of this lifetime ended, for the operations log.
// It answers false for an end this owner has not observed.
func (r Root) ProcessEnd(ctx context.Context, reference audit.Reference) (audit.Fact, bool) {
	if r.Lifetime.Err() != nil {
		return audit.Fact{}, false
	}
	connector := r.Connector()
	query := AuditQuery{OperationID: reference.OperationID, BuildID: reference.BuildID, RuntimeID: reference.RuntimeID}
	observed, _ := connector.Audit(query)
	if !observed.Observed {
		return audit.Fact{}, false
	}
	found, _ := connector.Details(ctx, query)
	return factOf(observed.Audit, *found), true
}

// factOf is one end as the log takes it. Excerpts the log cannot read are marked
// damaged, which refuses the whole fact.
func factOf(end TerminalAudit, found DetailsResult) audit.Fact {
	fact := audit.Fact{OperationID: end.OperationID, BuildID: end.BuildID, RuntimeID: end.RuntimeID, ExitSignal: uint32(end.ExitSignal),
		Facts: audit.Facts{RootWaited: end.RootWaited, OutputDrained: end.OutputDrained, GroupCleanup: string(end.GroupCleanup),
			DescendantCleanup: string(end.DescendantCleanup), TimedOut: end.TimedOut, AuthorityLost: end.AuthorityLost}}
	if end.ExitCode != nil {
		code := uint32(*end.ExitCode)
		fact.ExitCode = &code
	}
	details := found.Details
	if !found.Available {
		unavailable := empty("unavailable", "filter_unavailable")
		details = AuditDetails{Command: unavailable, Stdout: unavailable, Stderr: unavailable}
	}
	read, ok := audit.ParseDetails(audit.Marshal(audit.Details{Command: excerptOf(details.Command), Stdout: excerptOf(details.Stdout), Stderr: excerptOf(details.Stderr)}))
	if !ok {
		fact.Damaged = true
		return fact
	}
	fact.Details = &read
	return fact
}

// excerptOf omits what an excerpt does not say.
func excerptOf(value AuditExcerpt) audit.Excerpt {
	result := audit.Excerpt{State: value.State}
	if value.Reason != "" {
		result.Reason = &value.Reason
	}
	if value.Text != "" {
		result.Text = &value.Text
	}
	return result
}
