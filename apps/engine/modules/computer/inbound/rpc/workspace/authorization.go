package workspace

import (
	"context"
	"unicode/utf8"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// pathLimit is the longest path of a read, in bytes, as the wire has it.
const pathLimit = 4096

// Authorize is the diagnostic binding that the route's current authority grants
// over one whole read, or "" for no authority. It opens nothing. It is no method
// of a connection: the operations log answers a diagnostic lookup under it.
func (r Route) Authorize(ctx context.Context, in *computerv1.ReadRequest) string {
	return authorizeRead(ctx, r.take, in)
}

// authorizeRead asks under the lease that take gives for this one read. Whatever
// refuses is no authority: a refusal is not told and starts no second call.
func authorizeRead(ctx context.Context, take taking, in *computerv1.ReadRequest) string {
	if take == nil || !whole(in) {
		return ""
	}
	service, err := take(ctx, bindingOf(in), authority.Read)
	if err != nil || service == nil {
		return ""
	}
	out, err := service.AuthorizeReadDiagnostic(ctx, workspacesvc.AuthorizeReadDiagnosticQuery{WorkspaceID: in.GetWorkspaceId(), RelativePath: in.GetRelativePath()})
	if err != nil {
		return ""
	}
	return out.Binding
}

// whole tells whether in is a read of a whole file that the wire would admit.
func whole(in *computerv1.ReadRequest) bool {
	for _, id := range []string{in.GetOwnerId(), in.GetSessionId(), in.GetTaskId(), in.GetParticipantId(), in.GetTurnId(), in.GetCallId(), in.GetWorkspaceId()} {
		if !wire.ValidID(id) {
			return false
		}
	}
	return in.GetRange() == nil && in.GetRelativePath() != "" && len(in.GetRelativePath()) <= pathLimit && utf8.ValidString(in.GetRelativePath())
}
