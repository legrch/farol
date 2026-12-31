package process

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Records is the part of the root's operation ledger its commands use.
type Records interface {
	Processes() (repo.Ledger[*Attempt], error)
}

// Writer is the root's mutation owner as its commands use it now. The zero
// value is a composition without one.
type Writer struct {
	Records Records
	// Repository is the journal of the root's commands. Without it they refuse,
	// and the records still answer for the attempts they hold.
	Repository repo.ProcessJournal
}

// WriterOf is a mutation owner as the composing root reads it. The zero records
// stay absent, so that every operation refuses them.
func WriterOf[R interface {
	comparable
	Records
}](records R, repository repo.ProcessJournal) Writer {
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
	Observe func(processdomain.Seal) (client.ObservationWorkspace, error)
	Clock   func() port.Clock
	Timers  client.Timers
	Engine  capability.ProcessEngine
	// Lifetime is the backend lifetime. No end is read after it.
	Lifetime context.Context
	Filter   output.Filter
	Codec    client.AuditCodec
	Slots    chan struct{}
	Valid    func(string) bool
	// Retirement is the refusal a failed drain leaves on the ledger.
	Retirement func() error
}

var _ peer.ProcessEnds = Root{}

func (r Root) writer() Writer {
	if r.Writer == nil {
		return Writer{}
	}
	return r.Writer()
}

// Connector is the connector process operations over the root's current state.
// Without a ledger or a journal the operations refuse, and without a ledger a
// drain has nothing to do. A ledger of another root, or one without a journal,
// still answers for the attempts it holds.
func (r Root) Connector() *Service {
	connector, _ := r.read()
	return connector
}

// read is the operations over one read of the ledger. Its error says that an
// owner has a ledger nobody can read; the operations then refuse.
func (r Root) read() (*Service, error) {
	w := r.writer()
	view, err := w.view()
	return New(r.dependencies(w, view)), err
}

func (r Root) dependencies(w Writer, view repo.Ledger[*Attempt]) Dependencies {
	if view == nil {
		return Dependencies{Valid: r.Valid}
	}
	id := r.Identity()
	return Dependencies{Ledger: view, Journal: w.Repository, Claim: r.Claim,
		OwnerID: id.OwnerID, ComputerID: id.ComputerID, ProfileID: id.ProfileID,
		Observe: r.Observe, Clock: r.Clock(), Timers: r.Timers, Engine: r.Engine,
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

// ProcessEnd is how one process of this lifetime ended, for the operations log.
// It answers false for an end this owner has not observed.
func (r Root) ProcessEnd(ctx context.Context, reference audit.Reference) (audit.Fact, bool) {
	if r.Lifetime.Err() != nil {
		return audit.Fact{}, false
	}
	connector := r.Connector()
	query := AuditQuery{OperationID: reference.OperationID, BuildID: reference.BuildID, RuntimeID: reference.RuntimeID}
	observed, _ := connector.Audit(ctx, query)
	if !observed.Observed {
		return audit.Fact{}, false
	}
	found, _ := connector.Details(ctx, DetailsQuery(query))
	return factOf(observed.Audit, *found), true
}

// factOf is one end as the log takes it. Excerpts the log cannot read are marked
// damaged, which refuses the whole fact.
func factOf(end processdomain.TerminalAudit, found DetailsResult) audit.Fact {
	fact := audit.Fact{OperationID: end.OperationID, BuildID: end.BuildID, RuntimeID: end.RuntimeID, ExitSignal: uint32(end.ExitSignal),
		Facts: audit.Facts{Mode: end.Mode, RootWaited: end.RootWaited, OutputDrained: end.OutputDrained, GroupCleanup: string(end.GroupCleanup),
			DescendantCleanup: string(end.DescendantCleanup), TimedOut: end.TimedOut, AuthorityLost: end.AuthorityLost}}
	if end.ExitCode != nil {
		code := uint32(*end.ExitCode)
		fact.ExitCode = &code
	}
	details := found.Details
	if !found.Available {
		unavailable := processdomain.AuditExcerpt{State: "unavailable", Reason: "filter_unavailable"}
		details = processdomain.AuditDetails{Command: unavailable, Stdout: unavailable, Stderr: unavailable}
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
func excerptOf(value processdomain.AuditExcerpt) audit.Excerpt {
	result := audit.Excerpt{State: value.State}
	if value.Reason != "" {
		result.Reason = &value.Reason
	}
	if value.Text != "" {
		result.Text = &value.Text
	}
	return result
}

// ObserveOver observes the physical workspace of one original seal through the
// native observer open builds over that workspace's identity.
func ObserveOver[W client.ObservationWorkspace](open func(client.ObservedWorkspace) (W, error)) func(processdomain.Seal) (client.ObservationWorkspace, error) {
	return func(seal processdomain.Seal) (client.ObservationWorkspace, error) {
		return open(client.ObservedWorkspace{WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity})
	}
}
