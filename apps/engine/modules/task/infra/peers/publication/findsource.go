package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

// The answers of the source's owner.
const (
	available = "available"
	absent    = "absent"
)

// Resolver is the published owner of the saved source. It parses the saved facts
// and derives eligibility and exact metadata.
type Resolver interface {
	Resolve(context.Context, sourcepeer.Request) (*sourcepeer.Response, error)
}

// Sources derives the source of a publication from its saved facts.
type Sources struct {
	Owner Resolver
}

var _ capabilityport.TaskPublicationSources = Sources{}

// Source maps the owner's answer value for value. A failure and an answer that
// contradicts itself are refusals, never an absent source.
func (s Sources) FindSource(ctx context.Context, input capabilityport.FindSourceParams) (*publication.Source, error) {
	snapshot, nowMillis, journalOnly := input.Snapshot, input.NowMillis, input.JournalOnly

	if s.Owner == nil {
		return nil, domain.ErrUnavailable
	}
	result, err := s.Owner.Resolve(ctx, sourcepeer.Request{
		Settings:    snapshot,
		NowMillis:   nowMillis,
		JournalOnly: journalOnly,
	})
	switch {
	case err != nil || result == nil:
		return nil, domain.ErrUnavailable
	case result.Status == absent && result.Source == nil:
		return nil, nil
	case result.Status != available || result.Source == nil:
		return nil, domain.ErrUnavailable
	}
	return published(result.Source), nil
}

func published(x *sourcepeer.CodexSource) *publication.Source {
	out := &publication.Source{
		ProjectID:                  x.ProjectID,
		WorkspaceID:                x.WorkspaceID,
		Project:                    task.Root(x.Project),
		Writer:                     task.Root(x.Writer),
		ModelAlias:                 x.ModelAlias,
		Model:                      x.Model,
		ConfigDigest:               x.ConfigDigest,
		ExecutablePath:             x.ExecutablePath,
		ExecutableSHA256:           x.ExecutableSHA256,
		SocketPath:                 x.SocketPath,
		ExpectedCodexHome:          x.ExpectedCodexHome,
		Protocol:                   x.Protocol,
		BaseSchemaSHA256:           x.BaseSchemaSHA256,
		HandoffSchemaSHA256:        x.HandoffSchemaSHA256,
		Sandbox:                    x.Sandbox,
		ApprovalPolicy:             x.ApprovalPolicy,
		GrantedAt:                  x.GrantedAt,
		ExpiresAt:                  x.ExpiresAt,
		HostGeneration:             x.HostGeneration,
		ComputerGeneration:         x.ComputerGeneration,
		GrantHostGeneration:        x.GrantHostGeneration,
		GrantComputerGeneration:    x.GrantComputerGeneration,
		VerifiedWorkspaceID:        x.VerifiedWorkspaceID,
		VerifiedComputerGeneration: x.VerifiedComputerGeneration,
		Access:                     x.Access,
		ProjectBoundCreateStatus:   x.ProjectBoundCreateStatus,
	}
	if x.Effort != nil {
		out.Effort = *x.Effort
	}
	if x.Followup != nil {
		followup := publication.Control(*x.Followup)
		out.Followup = &followup
	}
	return out
}
