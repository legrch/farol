// Package route adapts the Computer's published Task route to the settings owner
// that Task approves a route with.
package route

import (
	"context"
	"time"

	routect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Settings asks one contract. An absent contract refuses by itself.
type Settings struct {
	Contract *routect.Contract
	// Closed reports a desktop that quits, or has not said what it knows. It admits
	// no change, so nothing may be given up for one.
	Closed func() bool
	// Commanded is told as a change of the settings begins, and as it was answered.
	// What is only checked changes nothing, and nobody is told of it.
	Commanded func(ctx context.Context, answered bool)
}

var _ peer.RouteSettings = Settings{}

func (s Settings) Facts(ctx context.Context) (peer.RouteFacts, error) {
	facts, err := s.Contract.Facts(ctx)
	return peer.RouteFacts{Revision: facts.Revision, Settings: facts.Settings}, err
}

func (s Settings) Admits(ctx context.Context) (string, error) {
	return s.Contract.Admits(ctx)
}

func (s Settings) Record(ctx context.Context, chosen peer.Route, revision uint64) (peer.RouteAnswer, error) {
	defer s.commanded(ctx)()
	return answer(s.Contract.Record(ctx, request(chosen, revision)))
}

func (s Settings) Clear(ctx context.Context) (peer.RouteAnswer, error) {
	defer s.commanded(ctx)()
	return answer(s.Contract.Clear(ctx))
}

func (s Settings) commanded(ctx context.Context) (answered func()) {
	if s.Commanded == nil || s.Closed != nil && s.Closed() {
		return func() {}
	}
	s.Commanded(ctx, false)
	return func() { s.Commanded(ctx, true) }
}

func request(chosen peer.Route, revision uint64) routect.Request {
	return routect.Request{Revision: revision, Transport: chosen.Transport, SocketPath: chosen.SocketPath, ExpectedCodexHome: chosen.ExpectedCodexHome,
		WorkspaceID: chosen.WorkspaceID, ProjectID: chosen.ProjectID, ThreadID: chosen.ThreadID, TurnID: chosen.TurnID,
		ProjectRoot: chosen.Project.Path, Project: identity(chosen.Project), Writer: identity(chosen.Writer), GitCommonDirectory: chosen.Writer.GitCommonDirectory,
		Sandbox: chosen.Sandbox, ApprovalPolicy: chosen.ApprovalPolicy, ComputerGeneration: chosen.ComputerGeneration, HostGeneration: chosen.HostGeneration,
		ApprovedAt: time.UnixMilli(chosen.ApprovedAtMillis), ExpiresAt: time.UnixMilli(chosen.ExpiresAtMillis)}
}

func identity(root task.Root) routect.Identity {
	return routect.Identity{Device: root.Device, Inode: root.Inode}
}

var statuses = map[routect.Status]task.RouteStatus{
	routect.Done: task.RouteDone, routect.Refused: task.RouteRefused, routect.Unknown: task.RouteUnknown,
}

func answer(response routect.Response, err error) (peer.RouteAnswer, error) {
	if err != nil {
		return peer.RouteAnswer{}, err
	}
	return peer.RouteAnswer{Status: statuses[response.Status], Code: response.Code}, nil
}
