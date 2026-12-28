// Package approval adapts Computer's published approval to the grant a Task
// source is joined with.
package approval

import (
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
)

// Grant maps the published approval value for value, order and duplicates
// included.
func Grant(in approvalct.Response) peer.TaskGrant {
	out := peer.TaskGrant{Generation: in.Generation, ExpiresAt: in.ExpiresAt, Excluded: append([]string(nil), in.Excluded...)}
	for _, w := range in.Workspaces {
		out.Workspaces = append(out.Workspaces, peer.TaskGrantWorkspace{WorkspaceID: w.WorkspaceID, Root: w.Root, Access: w.Access, GitCommonDirectory: w.GitCommonDirectory, HistoryApproved: w.HistoryApproved})
	}
	return out
}
