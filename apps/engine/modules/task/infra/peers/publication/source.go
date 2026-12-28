package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

// The answers of the source's owner.
const (
	available = "available"
	absent    = "absent"
)

// Resolver is the published owner of the saved source. It parses the saved facts
// and derives eligibility and exact metadata.
type Resolver interface {
	Resolve(context.Context, sourcect.Request) (*sourcect.Response, error)
}

// Sources derives the source of a publication from its saved facts.
type Sources struct{ Owner Resolver }

var _ capability.TaskPublicationSources = Sources{}

// Source maps the owner's answer value for value. A failure and an answer that
// contradicts itself are refusals, never an absent source.
func (s Sources) Source(ctx context.Context, snapshot []byte, nowMillis int64) (*peer.TaskPublicationSource, *peer.TaskPublicationRead, error) {
	if s.Owner == nil {
		return nil, nil, task.ErrUnavailable
	}
	result, err := s.Owner.Resolve(ctx, sourcect.Request{Settings: snapshot, NowMillis: nowMillis})
	switch {
	case err != nil || result == nil:
		return nil, nil, task.ErrUnavailable
	case result.Status == absent && result.Source == nil && result.Read == nil:
		return nil, nil, nil
	case result.Status != available || result.Source == nil:
		return nil, nil, task.ErrUnavailable
	}
	var read *peer.TaskPublicationRead
	if result.Read != nil {
		read = &peer.TaskPublicationRead{ThreadID: result.Read.ThreadID, TurnID: result.Read.TurnID}
	}
	return published(result.Source), read, nil
}

func published(x *sourcect.CodexSource) *peer.TaskPublicationSource {
	out := &peer.TaskPublicationSource{
		ProjectID: x.ProjectID, WorkspaceID: x.WorkspaceID, Project: task.Root(x.Project), Writer: task.Root(x.Writer),
		ModelAlias: x.ModelAlias, Model: x.Model, ConfigDigest: x.ConfigDigest,
		ExecutablePath: x.ExecutablePath, ExecutableSHA256: x.ExecutableSHA256, SocketPath: x.SocketPath, ExpectedCodexHome: x.ExpectedCodexHome,
		Protocol: x.Protocol, BaseSchemaSHA256: x.BaseSchemaSHA256, HandoffSchemaSHA256: x.HandoffSchemaSHA256,
		Sandbox: x.Sandbox, ApprovalPolicy: x.ApprovalPolicy, GrantedAt: x.GrantedAt, ExpiresAt: x.ExpiresAt,
		HostGeneration: x.HostGeneration, ComputerGeneration: x.ComputerGeneration,
		GrantHostGeneration: x.GrantHostGeneration, GrantComputerGeneration: x.GrantComputerGeneration,
		VerifiedWorkspaceID: x.VerifiedWorkspaceID, VerifiedComputerGeneration: x.VerifiedComputerGeneration,
		Access: x.Access, ProjectBoundCreateStatus: x.ProjectBoundCreateStatus,
	}
	if x.Effort != nil {
		out.Effort = *x.Effort
	}
	if x.Followup != nil {
		followup := peer.TaskPublicationFollowup(*x.Followup)
		out.Followup = &followup
	}
	return out
}
