package publication

import (
	"context"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	app "github.com/legrch/farol/modules/task/app/services/source"
	sourcect "github.com/legrch/farol/modules/task/contracts/source"
	"github.com/legrch/farol/modules/task/domain/task"
)

// Resolver is the Task current source owner. Composition supplies no desktop
// override: saved facts are parsed at the host boundary and the owner derives
// eligibility and exact metadata.
type Resolver interface {
	Resolve(context.Context, sourcect.Request) (*sourcect.Response, error)
}

// Derive transports one publication's saved facts to the owner and maps the
// metadata back. Computer-only producers may explicitly omit Task metadata.
// Omission clears it; no positive TS-derived selection or fallback is admitted
// on the wire.
func Derive(ctx context.Context, resolver Resolver, facts *wire.TaskCurrentSourceFacts) (*wire.TaskCodexSource, *wire.TaskCodexReadSelection, error) {
	if facts == nil {
		return nil, nil, nil
	}
	if resolver == nil || ctx == nil || ctx.Err() != nil {
		return nil, nil, task.ErrUnavailable
	}
	now, err := strconv.ParseInt(facts.NowMillis, 10, 64)
	if err != nil || strconv.FormatInt(now, 10) != facts.NowMillis || now < -9007199254740991 || now > 9007199254740991 {
		return nil, nil, task.ErrUnavailable
	}
	result, err := resolver.Resolve(ctx, sourcect.Request{Settings: []byte(facts.Snapshot), NowMillis: now})
	if ctx.Err() != nil || err != nil || result == nil {
		return nil, nil, task.ErrUnavailable
	}
	switch result.Status {
	case app.Absent:
		if result.Source != nil || result.Read != nil {
			return nil, nil, task.ErrUnavailable
		}
		return nil, nil, nil
	case app.Available:
		if result.Source == nil {
			return nil, nil, task.ErrUnavailable
		}
	default:
		return nil, nil, task.ErrUnavailable
	}
	var read *wire.TaskCodexReadSelection
	if result.Read != nil {
		read = &wire.TaskCodexReadSelection{ThreadId: result.Read.ThreadID, TurnId: result.Read.TurnID}
	}
	source := wireSource(result.Source)
	// Nothing of the controls is saved: they come beside the saved facts.
	source.Controls = facts.Controls
	return source, read, nil
}

func wireSource(x *sourcect.CodexSource) *wire.TaskCodexSource {
	root := func(r sourcect.Root) wire.TaskSourceRoot {
		return wire.TaskSourceRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
	}
	out := &wire.TaskCodexSource{
		ProjectId: x.ProjectID, WorkspaceId: x.WorkspaceID, Project: root(x.Project), Writer: root(x.Writer),
		ModelAlias: x.ModelAlias, Model: x.Model, ConfigDigest: x.ConfigDigest,
		ExecutablePath: x.ExecutablePath, ExecutableSha256: x.ExecutableSHA256, Protocol: x.Protocol,
		BaseSchemaSha256: x.BaseSchemaSHA256, HandoffSchemaSha256: x.HandoffSchemaSHA256,
		SocketPath: x.SocketPath, ExpectedCodexHome: x.ExpectedCodexHome, Sandbox: x.Sandbox, ApprovalPolicy: x.ApprovalPolicy,
		GrantedAt: x.GrantedAt, ExpiresAt: x.ExpiresAt, HostGeneration: x.HostGeneration, ComputerGeneration: x.ComputerGeneration,
		GrantHostGeneration: x.GrantHostGeneration, GrantComputerGeneration: x.GrantComputerGeneration,
		VerifiedWorkspaceId: x.VerifiedWorkspaceID, VerifiedComputerGeneration: x.VerifiedComputerGeneration,
		Access: x.Access, ProjectBoundCreateStatus: x.ProjectBoundCreateStatus,
	}
	if x.Control {
		control := true
		out.Control = &control
	}
	if x.Effort != nil {
		value := *x.Effort
		out.Effort = &value
	}
	if x.Followup != nil {
		q := x.Followup
		out.Followup = &wire.TaskSourceFollowup{Kind: q.Kind, Protocol: q.Protocol, BaseSchemaSha256: q.BaseSchemaSHA256, SchemaSha256: q.SchemaSHA256}
	}
	return out
}
