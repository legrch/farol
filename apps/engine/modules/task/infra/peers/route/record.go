package route

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (s Client) Record(ctx context.Context, chosen peer.Route, revision uint64) (peer.RouteAnswer, error) {
	defer s.commanded(ctx)()
	return answer(s.Contract.Record(ctx, request(chosen, revision)))
}

func request(chosen peer.Route, revision uint64) route.Request {
	return route.Request{Revision: revision, Transport: chosen.Transport, SocketPath: chosen.SocketPath, ExpectedCodexHome: chosen.ExpectedCodexHome,
		WorkspaceID: chosen.WorkspaceID, ProjectID: chosen.ProjectID, ThreadID: chosen.ThreadID, TurnID: chosen.TurnID,
		ProjectRoot: chosen.Project.Path, Project: identity(chosen.Project), Writer: identity(chosen.Writer), GitCommonDirectory: chosen.Writer.GitCommonDirectory,
		Sandbox: chosen.Sandbox, ApprovalPolicy: chosen.ApprovalPolicy, ComputerGeneration: chosen.ComputerGeneration, HostGeneration: chosen.HostGeneration,
		ApprovedAt: time.UnixMilli(chosen.ApprovedAtMillis), ExpiresAt: time.UnixMilli(chosen.ExpiresAtMillis)}
}

func identity(root task.Root) route.Identity {
	return route.Identity{Device: root.Device, Inode: root.Inode}
}
