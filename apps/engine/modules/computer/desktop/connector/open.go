package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// Open is asked by StartSession alone and is no wire method. Its caller supplies
// exact acknowledged settings provenance, never workspaces/capabilities or
// execution IDs. The request is validated before the session's admission, as for
// Close; the session service owns the Open sequence.
func (h Host) Open(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
	if desktop.ValidateValue("ComputerConnectorOpen", in) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	cmd := session.OpenCommand{OperationID: operation, Publication: PublicationFromWire(in.Publication), RuntimeID: in.RuntimeId,
		ConnectorGeneration: in.ConnectorGeneration, LaunchDigest: in.LaunchDigest, Challenge: in.ChallengeSha256, LifecycleRoot: in.LifecycleRoot}
	if in.RecoveryFrom != nil {
		from := BindingFromWire(*in.RecoveryFrom)
		cmd.RecoveryFrom = &from
	}
	out, err := h.Sessions.Open(ctx, cmd)
	if err != nil {
		return nil, err
	}
	result := OpenedToWire(out.Opened)
	return &result, nil
}
