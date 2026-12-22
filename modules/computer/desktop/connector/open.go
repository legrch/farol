package connector

import (
	"context"
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// open is reachable only on the inherited host pipe. An Open whose
// participant owner refused before any publication is the exact
// before-publication refusal.
func (a Session) open(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerConnectorOpen", r.Body) != nil {
		return desktop.InvalidRequest()
	}
	var body wire.ComputerConnectorOpen
	if json.Unmarshal(r.Body, &body) != nil {
		return desktop.InvalidRequest()
	}
	value, err := a.Open(ctx, r.OperationID, body)
	var beforePublication *session.BeforePublication
	if errors.As(err, &beforePublication) {
		return &desktop.Outcome{Status: "refused", Code: "connector_open_refused_before_publication"}, nil
	}
	return desktop.Result(value, err)
}

// Open is reachable only on the inherited host pipe. Its caller supplies exact
// acknowledged settings provenance, never workspaces/capabilities or execution
// IDs. The wire request is validated before the session's admission, as for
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
