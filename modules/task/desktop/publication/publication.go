// Package publication is the Task desktop adapter for the Task metadata of one
// Computer publication: it derives the saved source, joins it with the approval
// and maps both directions of the wire. It owns no Store, lock, admission or
// provider.
package publication

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/app/ports/peer"
	app "github.com/legrch/farol/modules/task/app/services/publication"
	"github.com/legrch/farol/modules/task/domain/task"
	"github.com/legrch/farol/transport/desktop"
)

// Join validates the transported source and asks the Task owner to join it with
// the grant. The returned exact read pair is the adapter's own wire copy.
func Join(ctx context.Context, source *wire.TaskCodexSource, read *wire.TaskCodexReadSelection, profile string, grant peer.TaskGrant) (*peer.TaskPublication, *wire.TaskCodexReadSelection, error) {
	query := app.JoinQuery{ProfileID: profile, Grant: grant}
	if source != nil {
		if desktop.ValidateValue("TaskCodexSource", *source) != nil {
			return nil, nil, task.ErrUnavailable
		}
		query.Source = publicationSource(source)
	}
	if read != nil {
		query.Read = &peer.TaskPublicationRead{ThreadID: read.ThreadId, TurnID: read.TurnId}
	}
	result, err := app.New().Join(ctx, query)
	if err != nil {
		return nil, nil, err
	}
	var exact *wire.TaskCodexReadSelection
	if result.Read != nil {
		exact = &wire.TaskCodexReadSelection{ThreadId: result.Read.ThreadID, TurnId: result.Read.TurnID}
	}
	return result.Selection, exact, nil
}

func publicationSource(in *wire.TaskCodexSource) *peer.TaskPublicationSource {
	root := func(r wire.TaskSourceRoot) task.Root {
		return task.Root{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
	}
	out := &peer.TaskPublicationSource{
		ProjectID: in.ProjectId, WorkspaceID: in.WorkspaceId, Project: root(in.Project), Writer: root(in.Writer),
		ModelAlias: in.ModelAlias, Model: in.Model, ConfigDigest: in.ConfigDigest,
		ExecutablePath: in.ExecutablePath, ExecutableSHA256: in.ExecutableSha256, SocketPath: in.SocketPath, ExpectedCodexHome: in.ExpectedCodexHome,
		Protocol: in.Protocol, BaseSchemaSHA256: in.BaseSchemaSha256, HandoffSchemaSHA256: in.HandoffSchemaSha256,
		Sandbox: in.Sandbox, ApprovalPolicy: in.ApprovalPolicy, GrantedAt: in.GrantedAt, ExpiresAt: in.ExpiresAt,
		HostGeneration: in.HostGeneration, ComputerGeneration: in.ComputerGeneration,
		GrantHostGeneration: in.GrantHostGeneration, GrantComputerGeneration: in.GrantComputerGeneration,
		VerifiedWorkspaceID: in.VerifiedWorkspaceId, VerifiedComputerGeneration: in.VerifiedComputerGeneration,
		Access: in.Access, ProjectBoundCreateStatus: in.ProjectBoundCreateStatus,
	}
	if in.Effort != nil {
		out.Effort = *in.Effort
	}
	if q := in.Followup; q != nil {
		out.Followup = &peer.TaskPublicationFollowup{Kind: q.Kind, Protocol: q.Protocol, BaseSchemaSHA256: q.BaseSchemaSha256, SchemaSHA256: q.SchemaSha256}
	}
	return out
}
