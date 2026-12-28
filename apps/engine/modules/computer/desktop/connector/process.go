package connector

import (
	"context"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	processct "github.com/legrch/farol/apps/engine/modules/computer/contracts/process"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

// ProcessConnector is the connector process operations over the root's current
// state.
func (c *Connector) ProcessConnector() *processsvc.Connector {
	return processsvc.NewConnector(c.processDependencies())
}

// processDependencies reads the root's current state. Without a ledger the
// operations refuse, and a drain has nothing to do. A ledger of another root
// still answers for the attempts it holds.
func (c *Connector) processDependencies() processsvc.ConnectorDependencies {
	w := c.writer()
	if w.Records == nil {
		return processsvc.ConnectorDependencies{Valid: envelope.ValidID}
	}
	view, err := w.Records.Processes()
	if err != nil {
		return processsvc.ConnectorDependencies{Valid: envelope.ValidID}
	}
	reservations, _ := w.Repository.(processsvc.Reservations)
	results, _ := w.Repository.(processsvc.StoredResults)
	publisher, _ := w.Repository.(processsvc.Publisher)
	outputs, _ := w.Repository.(processsvc.StoredOutput)
	id := c.Identify()
	return processsvc.ConnectorDependencies{Ledger: view, Claim: c.Claims,
		OwnerID: id.OwnerID, ComputerID: id.ComputerID, ProfileID: id.ProfileID,
		Reservations: reservations, Results: results, Outputs: outputs, Publisher: publisher, Observe: c.Observe,
		Clock: c.Clock, Timers: systemclock.System{}, Gate: func() processsvc.Gate { return &sync.Mutex{} },
		Lifetime: c.Lifetime, Filter: c.AuditFilter, Codec: c.AuditCodec, Slots: c.auditSlots, Valid: envelope.ValidID, Retirement: processRetirement}
}

// processRetirement is the refusal a failed process drain leaves on the ledger.
func processRetirement() error {
	return &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}
}

// DrainProcesses drains the connector process operations for a native
// retirement. Without a mutation owner there is nothing to drain; an owner
// whose ledger cannot be read may still hold attempts, so it is unknown.
func (c *Connector) DrainProcesses(ctx context.Context) error {
	if w := c.writer(); w.Records != nil {
		if _, err := w.Records.Processes(); err != nil {
			return processRetirement()
		}
	}
	_, err := c.ProcessConnector().Drain(ctx, processsvc.DrainCommand{})
	return err
}

// CommandsEnded reports whether every command of the connector has ended, and
// waits for it within the given time. Commands that nobody can count have not.
func (c *Connector) CommandsEnded(ctx context.Context, within time.Duration) bool {
	if w := c.writer(); w.Records != nil {
		if _, err := w.Records.Processes(); err != nil {
			return false
		}
	}
	bounded, done := context.WithTimeout(ctx, within)
	defer done()
	ended, err := c.ProcessConnector().Ended(bounded, processsvc.EndedQuery{Wait: within > 0})
	return err == nil && ended.Ended
}

// SelectShell answers a producer's contract refusals in process terms.
func SelectShell(selectLaunch capability.ShellSelection) capability.ShellSelection {
	if selectLaunch == nil {
		return nil
	}
	return func(ctx context.Context, lease capability.Execution, in client.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		prepared, workspace, err := selectLaunch(ctx, lease, in)
		return prepared, workspace, processct.ServiceFailure(err)
	}
}

// Observer observes the physical workspace of one original seal through the
// native observer open builds over that workspace's identity.
func Observer[W processsvc.ObservationWorkspace](open func(processsvc.ObservedWorkspace) (W, error)) func(processsvc.Seal) (processsvc.ObservationWorkspace, error) {
	return func(seal processsvc.Seal) (processsvc.ObservationWorkspace, error) {
		return open(processsvc.ObservedWorkspace{WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity})
	}
}
