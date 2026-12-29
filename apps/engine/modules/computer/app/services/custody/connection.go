package custody

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Connection is the owner of the connector key as the connection asks it.
type Connection struct{ Custody *Service }

var _ capability.ConnectionKeys = Connection{}

// Configure makes the key change of saving and connecting, whose caller holds
// the reservation and the slot.
func (k Connection) Configure(ctx context.Context, change capability.KeyChange) capability.KeyAnswer {
	command := ConfigureCommand{TunnelID: change.TunnelID, Key: change.Key, Setup: &Setup{Binding: &change.Binding}, Held: true}
	if named := change.Recovery; named != nil {
		command.Setup.Recovery = &Recovery{Generation: named.Generation, Revision: named.Revision, TunnelID: named.TunnelID}
	}
	result, err := k.Custody.Configure(ctx, command)
	if err != nil {
		return capability.KeyAnswer{Status: connector.RecordUnknown, Code: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN"}
	}
	answer := capability.KeyAnswer{Status: result.Status, Code: result.Code}
	if result.Status == Done && result.Document != nil {
		answer.Revision = result.Document.Count("revision")
	}
	if held := result.Recovery; held != nil {
		answer.Recovery = &connector.KeyRecovery{Generation: held.Generation, Revision: held.Revision, TunnelID: held.TunnelID}
	}
	return answer
}
