package intent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/transport/desktop"
)

// Concurrent, like withdrawal: it writes Chat's journal, and the browser replies
// arrive on the same pipe. A reply read during that write fences nothing: an
// observation is answered Busy, and a Prepare or Send holds the journal until
// its own reply is settled.
func (a *Adapter) admission() desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var in wire.ChatComputerAdmissionRequest
		if r.OperationID == "" || desktop.DecodeBody(r, "ChatComputerAdmissionRequest", &in) != nil {
			return desktop.InvalidRequest()
		}
		value, err := a.Admit(ctx, r.OperationID, in)
		return desktop.Result(value, err)
	}}
}

// Admit admits one preview. The operation ID is checked by the claim.
func (a *Adapter) Admit(ctx context.Context, operation string, in wire.ChatComputerAdmissionRequest) (*wire.ChatComputerAdmissionResponse, error) {
	if a.owner == nil {
		return nil, workspacect.StoreUnavailable()
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	digest := sha256.Sum256(raw)
	out, err := a.owner.Admit(ctx, intentsvc.AdmitCommand{
		OperationID: operation,
		Invalid:     desktop.ValidateValue("ChatComputerAdmissionRequest", in) != nil || !desktop.ValidID(in.SessionId) || !desktop.ValidID(in.TaskId) || !desktop.ValidID(in.TurnId),
		Publication: a.publication(in.Publication), SessionID: in.SessionId, TaskID: in.TaskId, TurnID: in.TurnId,
		WorkspaceIDs: in.WorkspaceIds, Digest: hex.EncodeToString(digest[:]),
	})
	if err != nil {
		return nil, err
	}
	v := out.Receipt
	return &wire.ChatComputerAdmissionResponse{OwnerId: v.OwnerID, SessionId: v.SessionID, TaskId: v.TaskID, TaskEpoch: v.TaskEpoch, ParticipantId: v.ParticipantID, TurnId: v.TurnID, Generation: v.Generation, AdmissionOperationId: v.OperationID, StoreRevision: v.StoreRevision}, nil
}
