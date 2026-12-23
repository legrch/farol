package connector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// close is reachable only on the inherited host pipe.
func (a Session) close(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerConnectorClose", r.Body) != nil {
		return desktop.InvalidRequest()
	}
	var body wire.ComputerConnectorClose
	if json.Unmarshal(r.Body, &body) != nil {
		return desktop.InvalidRequest()
	}
	value, err := a.Close(ctx, r.OperationID, body)
	return desktop.Result(value, err)
}

// Close validates the wire request and hands the slot's Close to the session
// service. The acknowledgement digest is taken over the exact reply bytes.
func (h Host) Close(ctx context.Context, operation string, in wire.ComputerConnectorClose) (*wire.ComputerConnectorClosed, error) {
	if desktop.ValidateValue("ComputerConnectorClose", in) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	parent := ""
	if in.OriginalStopParent != nil {
		parent = *in.OriginalStopParent
	}
	id := h.Home.Identity()
	var result *wire.ComputerConnectorClosed
	_, err := h.Sessions.Close(ctx, session.CloseCommand{OperationID: operation, Binding: BindingFromWire(in.Binding),
		OriginalStopParent: parent, Ordinary: in.Reason == nil, OwnerStop: in.Reason != nil && *in.Reason == "owner_stop",
		OwnerID: id.OwnerID, ComputerID: id.ComputerID, Ledger: h.Home.Ledger(),
		Acknowledge: func(recovery string) (string, error) {
			result = &wire.ComputerConnectorClosed{Binding: in.Binding, Closed: true, Recovery: &recovery}
			return closedDigest(result)
		}})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// closedDigest is the digest of a Close reply's wire bytes: what the session
// retains, what an original stop's journal is handed and what it compares.
func closedDigest(reply *wire.ComputerConnectorClosed) (string, error) {
	bytes, err := json.Marshal(reply)
	if err != nil {
		return "", err
	}
	d := sha256.Sum256(bytes)
	return hex.EncodeToString(d[:]), nil
}
