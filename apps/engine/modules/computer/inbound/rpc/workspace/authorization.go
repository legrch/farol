package workspace

import (
	"context"
	"unicode/utf8"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// pathLimit is the longest path of a read, in bytes, as the wire has it.
const pathLimit = 4096

// Authorize maps a whole-file diagnostic request to its binding. The
// operation log treats any refusal as an absent binding.
func (c Calls) Authorize(ctx context.Context, in *computerv1.ReadRequest) string {
	if c.service == nil || !whole(in) {
		return ""
	}
	out, err := c.service.AuthorizeReadDiagnostic(ctx, workspacesvc.AuthorizeReadDiagnosticQuery{
		Expected:     bindingOf(in),
		WorkspaceID:  in.GetWorkspaceId(),
		RelativePath: in.GetRelativePath(),
	})
	if err != nil {
		return ""
	}
	return out.Binding
}

// whole tells whether in is a read of a whole file that the wire would admit.
func whole(in *computerv1.ReadRequest) bool {
	for _, id := range []string{in.GetOwnerId(), in.GetSessionId(), in.GetTaskId(), in.GetParticipantId(), in.GetTurnId(), in.GetCallId(), in.GetWorkspaceId()} {
		if !identity.ValidID(id) {
			return false
		}
	}
	return in.GetRange() == nil && in.GetRelativePath() != "" && len(in.GetRelativePath()) <= pathLimit && utf8.ValidString(in.GetRelativePath())
}
