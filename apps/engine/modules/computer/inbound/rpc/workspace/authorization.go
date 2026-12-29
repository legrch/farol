package workspace

import (
	"context"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// pathLimit is the longest path of a read, in bytes, as the wire has it.
const pathLimit = 4096

// Authorize is the diagnostic binding that the route's current authority grants
// over one whole read, or "" for no authority. It opens nothing. It is no method
// of a connection: the operations log answers a diagnostic lookup under it.
func (r Route) Authorize(ctx context.Context, in workspacect.ReadRequest) string {
	return authorizeRead(ctx, r.readContract, in)
}

// authorizeRead asks the contract that resolve gives for this one read. Whatever
// refuses is no authority: a refusal is not told and starts no second call.
func authorizeRead(ctx context.Context, resolve workspacect.Factory[workspacect.ReadRequest], in workspacect.ReadRequest) string {
	if !whole(in) {
		return ""
	}
	contract, err := resolve(ctx, in)
	if err != nil || contract == nil {
		return ""
	}
	binding, err := contract.AuthorizeReadDiagnostic(ctx, in)
	if err != nil {
		return ""
	}
	return binding
}

// whole tells whether in is a read of a whole file that the wire would admit.
func whole(in workspacect.ReadRequest) bool {
	for _, id := range []string{in.OwnerID, in.SessionID, in.TaskID, in.ParticipantID, in.TurnID, in.CallID, in.WorkspaceID} {
		if !wire.ValidID(id) {
			return false
		}
	}
	return in.Range == nil && in.RelativePath != "" && len(in.RelativePath) <= pathLimit && utf8.ValidString(in.RelativePath)
}
