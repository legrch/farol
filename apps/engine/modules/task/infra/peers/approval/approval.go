// Package approval adapts Computer's published approval to the grant a Task
// source is joined with.
package approval

import (
	"context"

	approvalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// Grant maps the published approval value for value, order and duplicates
// included.
func Grant(in approvalpeer.Response) publication.Grant {
	out := publication.Grant{
		FullShell:   in.FullShell,
		JournalOnly: in.JournalOnly,
		Generation:  in.Generation,
		ExpiresAt:   in.ExpiresAt,
		Excluded:    append([]string(nil), in.Excluded...),
	}
	for _, w := range in.Workspaces {
		out.Workspaces = append(out.Workspaces, publication.GrantWorkspace{
			WorkspaceID:        w.WorkspaceID,
			Root:               w.Root,
			Access:             w.Access,
			GitCommonDirectory: w.GitCommonDirectory,
			HistoryApproved:    w.HistoryApproved,
		})
	}
	return out
}

// Project asks the issuer of this slot, never a participant named by the request.
// Computer names no Git common directory for a repository below the approved
// folder, which the asker has proven itself; one that it names and is another
// refuses that folder alone. A reader of stored work is admitted wherever
// Computer lets it be told, and never gets control. Otherwise a folder below is
// admitted for reading under any command mode and control over it needs full
// commands, and a folder that the participant may not read is refused as that
// folder alone.
func Project(c approvalpeer.Server) capabilityport.ProjectAccess {
	return func(ctx context.Context, q publication.AgentProject) (bool, error) {
		d, err := c.Current(ctx, approvalpeer.Request{
			OwnerID:     q.OwnerID,
			WorkspaceID: q.WorkspaceID,
			Root:        q.Root,
		})
		access := publication.AgentAccess{
			Commands: d.Commands,
			Allowed:  d.Allowed,
			Read:     d.Read,
			Write:    d.Write,
			Excluded: d.Excluded,
			Stored:   d.Stored,
		}
		unnamed := d.GitCommonDirectory == ""
		switch {
		case err != nil || q.Generation == 0 || q.Generation != d.Generation || q.GitCommonDirectory == "":
			return false, domain.ErrUnavailable
		case !unnamed && d.GitCommonDirectory != q.GitCommonDirectory:
			return false, domain.ErrIdentity
		case q.Stored && !access.Stored, !q.Stored && !access.CanRead():
			return false, domain.ErrAgentWorkspace
		case q.Stored:
			return false, nil
		}
		return access.Covers(q.Sandbox) && (!unnamed || d.Commands == "full"), nil
	}
}
