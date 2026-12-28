// Package approval adapts Computer's published approval to the grant a Task
// source is joined with.
package approval

import (
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// Grant maps the published approval value for value, order and duplicates
// included.
func Grant(in approvalct.Response) publication.Grant {
	out := publication.Grant{Generation: in.Generation, ExpiresAt: in.ExpiresAt, Excluded: append([]string(nil), in.Excluded...)}
	for _, w := range in.Workspaces {
		out.Workspaces = append(out.Workspaces, publication.GrantWorkspace{WorkspaceID: w.WorkspaceID, Root: w.Root, Access: w.Access, GitCommonDirectory: w.GitCommonDirectory, HistoryApproved: w.HistoryApproved})
	}
	return out
}
