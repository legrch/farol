package connector

import (
	"context"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func auditExcerptWire(value processsvc.AuditExcerpt) wire.ComputerProcessAuditExcerpt {
	result := wire.ComputerProcessAuditExcerpt{State: value.State}
	if value.Reason != "" {
		result.Reason = &value.Reason
	}
	if value.Text != "" {
		result.Text = &value.Text
	}
	return result
}

// OperationLog is the root's operations log as this connector offers it: on the
// host pipe, and to the process attached to a slot under that slot's path
// authority. The connector only carries the methods.
type OperationLog interface {
	Host() map[string]envelope.Method
	Socket(authorize envelope.Method) map[string]envelope.Method
	Close()
	Stopped(confirmed bool)
}

// terminalFact is how one process ended, nil where this owner has not observed
// a publication.
func terminalFact(ctx context.Context, connector *processsvc.Connector, query processsvc.AuditQuery) *wire.ComputerProcessTerminalAudit {
	audit, _ := connector.Audit(query)
	if !audit.Observed {
		return nil
	}
	fact := audit.Audit
	value := &wire.ComputerProcessTerminalAudit{OperationId: fact.OperationID, BuildId: fact.BuildID, RuntimeId: fact.RuntimeID,
		ExitSignal: uint32(fact.ExitSignal), RootWaited: fact.RootWaited, OutputDrained: fact.OutputDrained,
		GroupCleanup: string(fact.GroupCleanup), DescendantCleanup: string(fact.DescendantCleanup), TimedOut: fact.TimedOut, AuthorityLost: fact.AuthorityLost}
	if fact.ExitCode != nil {
		code := uint32(*fact.ExitCode)
		value.ExitCode = &code
	}
	if found, _ := connector.Details(ctx, query); found.Available {
		details := found.Details
		value.AuditDetails = &wire.ComputerProcessAuditDetails{Command: auditExcerptWire(details.Command), Stdout: auditExcerptWire(details.Stdout), Stderr: auditExcerptWire(details.Stderr)}
	} else {
		unavailable := "filter_unavailable"
		excerpt := wire.ComputerProcessAuditExcerpt{State: "unavailable", Reason: &unavailable}
		value.AuditDetails = &wire.ComputerProcessAuditDetails{Command: excerpt, Stdout: excerpt, Stderr: excerpt}
	}
	return value
}

// ProcessEnd is how one process of this lifetime ended, for the operations log.
func (c *Connector) ProcessEnd(ctx context.Context, operationID, buildID, runtimeID string) *wire.ComputerProcessTerminalAudit {
	if c.Lifetime.Err() != nil {
		return nil
	}
	return terminalFact(ctx, c.ProcessConnector(), processsvc.AuditQuery{OperationID: operationID, BuildID: buildID, RuntimeID: runtimeID})
}
