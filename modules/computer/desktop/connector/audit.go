package connector

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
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

// AuditMethod is a read-only host-pipe method, not an MCP capability. A
// missing fact says only that this owner has not observed a publication.
// connector returns the process operations over the root's current state.
func AuditMethod(lifetime context.Context, connector func() *processsvc.Connector) desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if ctx == nil || ctx.Err() != nil || connector == nil || lifetime.Err() != nil || r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerProcessAuditRequest", r.Body) != nil {
			return desktop.InvalidRequest()
		}
		var request wire.ComputerProcessAuditRequest
		if json.Unmarshal(r.Body, &request) != nil {
			return desktop.InvalidRequest()
		}
		result := wire.ComputerProcessAuditResult{State: "not_observed"}
		query := processsvc.AuditQuery{OperationID: request.OperationId, BuildID: request.BuildId, RuntimeID: request.RuntimeId}
		if audit, _ := connector().Audit(query); audit.Observed {
			fact := audit.Audit
			value := &wire.ComputerProcessTerminalAudit{OperationId: fact.OperationID, BuildId: fact.BuildID, RuntimeId: fact.RuntimeID,
				ExitSignal: uint32(fact.ExitSignal), RootWaited: fact.RootWaited, OutputDrained: fact.OutputDrained,
				GroupCleanup: string(fact.GroupCleanup), DescendantCleanup: string(fact.DescendantCleanup), TimedOut: fact.TimedOut, AuthorityLost: fact.AuthorityLost}
			if fact.ExitCode != nil {
				code := uint32(*fact.ExitCode)
				value.ExitCode = &code
			}
			if found, _ := connector().Details(ctx, query); found.Available {
				details := found.Details
				value.AuditDetails = &wire.ComputerProcessAuditDetails{Command: auditExcerptWire(details.Command), Stdout: auditExcerptWire(details.Stdout), Stderr: auditExcerptWire(details.Stderr)}
			} else {
				unavailable := "filter_unavailable"
				excerpt := wire.ComputerProcessAuditExcerpt{State: "unavailable", Reason: &unavailable}
				value.AuditDetails = &wire.ComputerProcessAuditDetails{Command: excerpt, Stdout: excerpt, Stderr: excerpt}
			}
			result.State, result.Fact = "observed", value
		}
		return desktop.Result(result, nil)
	}}
}

// AuditCodec owns the encoded form of the audit details this adapter sends;
// the application bounds one audit entry by its length.
type AuditCodec struct{}

type auditExcerpt struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Text   string `json:"text,omitempty"`
}

type auditDetails struct {
	Command auditExcerpt `json:"command"`
	Stdout  auditExcerpt `json:"stdout"`
	Stderr  auditExcerpt `json:"stderr"`
}

func auditRecord(details client.AuditDetails) auditDetails {
	return auditDetails{Command: auditExcerpt(details.Command), Stdout: auditExcerpt(details.Stdout), Stderr: auditExcerpt(details.Stderr)}
}

// Size is the encoded length of details.
func (AuditCodec) Size(details client.AuditDetails) (int, error) {
	encoded, err := json.Marshal(auditRecord(details))
	return len(encoded), err
}
