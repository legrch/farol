package approval

import (
	"context"

	approvalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// Client asks the approval of one slot about its folders.
type Client struct {
	server approvalpeer.Server
}

var _ capabilityport.ProjectAccess = Client{}

// New asks server, which composition bound to the participant of the slot.
func New(server approvalpeer.Server) Client {
	return Client{server: server}
}

// AdmitProject asks the issuer of this slot, never a participant named by the request.
// Computer names no Git common directory for a repository below the approved
// folder, which the asker has proven itself; one that it names and is another
// refuses that folder alone. A reader of stored work is admitted wherever
// Computer lets it be told, and never gets control. Otherwise a folder below is
// admitted for reading under any command mode and control over it needs full
// commands, and a folder that the participant may not read is refused as that
// folder alone.
func (c Client) AdmitProject(ctx context.Context, q publication.AgentProject) (bool, error) {
	d, err := c.server.Current(ctx, approvalpeer.Request{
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
