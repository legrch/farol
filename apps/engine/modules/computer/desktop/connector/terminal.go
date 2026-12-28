package connector

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Ends reads how processes ended from the owner of the running connector. It
// answers nil for an end it has not observed.
type Ends func(ctx context.Context, operationID, buildID, runtimeID string) *wire.ComputerProcessTerminalAudit

// ProcessEnd is one end as the log takes it. Excerpts the log cannot read are
// marked damaged, which refuses the whole fact.
func (read Ends) ProcessEnd(ctx context.Context, reference audit.Reference) (audit.Fact, bool) {
	end := read(ctx, reference.OperationID, reference.BuildID, reference.RuntimeID)
	if end == nil {
		return audit.Fact{}, false
	}
	fact := audit.Fact{OperationID: end.OperationId, BuildID: end.BuildId, RuntimeID: end.RuntimeId, ExitCode: end.ExitCode, ExitSignal: end.ExitSignal,
		Facts: audit.Facts{RootWaited: end.RootWaited, OutputDrained: end.OutputDrained, GroupCleanup: end.GroupCleanup,
			DescendantCleanup: end.DescendantCleanup, TimedOut: end.TimedOut, AuthorityLost: end.AuthorityLost}}
	if end.AuditDetails != nil {
		raw, err := json.Marshal(end.AuditDetails)
		details, ok := audit.ParseDetails(raw)
		if err != nil || !ok {
			fact.Damaged = true
		} else {
			fact.Details = &details
		}
	}
	return fact, true
}
