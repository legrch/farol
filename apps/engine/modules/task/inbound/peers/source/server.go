package source

import (
	"context"

	sourcesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type Request struct {
	Settings    []byte
	NowMillis   int64
	JournalOnly bool
}
type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

// resolver is what this contract asks of the source service.
type resolver interface {
	Resolve(context.Context, sourcesvc.ResolveQuery) (*sourcesvc.ResolveResult, error)
}

type Server struct{ service resolver }

func New(service resolver) *Server {
	// A nil service must stay absent so that Resolve refuses it.
	if service == (*sourcesvc.Service)(nil) {
		return &Server{}
	}
	return &Server{service: service}
}

func (c *Server) Resolve(ctx context.Context, in Request) (*Response, error) {
	if c == nil || c.service == nil || ctx == nil || ctx.Err() != nil {
		return nil, &Failure{Code: sourcesvc.Unavailable}
	}
	if len(in.Settings) > sourcesvc.MaxSnapshotBytes {
		return nil, &Failure{Code: sourcesvc.Invalid}
	}
	out, err := c.service.Resolve(ctx, sourcesvc.ResolveQuery{Settings: append([]byte(nil), in.Settings...), NowMillis: in.NowMillis, JournalOnly: in.JournalOnly})
	if ctx.Err() != nil {
		return nil, &Failure{Code: sourcesvc.Unavailable}
	}
	if err != nil {
		if failure, ok := err.(*sourcesvc.Failure); ok && failure.Code == sourcesvc.Invalid {
			return nil, &Failure{Code: sourcesvc.Invalid}
		}
		return nil, &Failure{Code: sourcesvc.Unavailable}
	}
	if out == nil || (out.Status != sourcesvc.Available && out.Status != sourcesvc.Absent) || (out.Status == sourcesvc.Available) != (out.Source != nil) {
		return nil, &Failure{Code: sourcesvc.Unavailable}
	}
	response := &Response{Status: out.Status}
	if out.Source != nil {
		response.Source = mapSource(out.Source)
	}
	if ctx.Err() != nil {
		return nil, &Failure{Code: sourcesvc.Unavailable}
	}
	return response, nil
}
func mapRoot(in task.Root) Root {
	return Root{Path: in.Path, Device: in.Device, Inode: in.Inode, GitCommonDirectory: in.GitCommonDirectory}
}
func mapSource(in *source.CodexSource) *CodexSource {
	out := &CodexSource{
		ProjectID:                  in.ProjectID,
		WorkspaceID:                in.WorkspaceID,
		ModelAlias:                 in.ModelAlias,
		Model:                      in.Model,
		ConfigDigest:               in.ConfigDigest,
		ExecutablePath:             in.ExecutablePath,
		ExecutableSHA256:           in.ExecutableSHA256,
		Protocol:                   in.Protocol,
		BaseSchemaSHA256:           in.BaseSchemaSHA256,
		HandoffSchemaSHA256:        in.HandoffSchemaSHA256,
		SocketPath:                 in.SocketPath,
		ExpectedCodexHome:          in.ExpectedCodexHome,
		Sandbox:                    in.Sandbox,
		ApprovalPolicy:             in.ApprovalPolicy,
		GrantedAt:                  in.GrantedAt,
		ExpiresAt:                  in.ExpiresAt,
		HostGeneration:             in.HostGeneration,
		ComputerGeneration:         in.ComputerGeneration,
		GrantHostGeneration:        in.GrantHostGeneration,
		GrantComputerGeneration:    in.GrantComputerGeneration,
		VerifiedWorkspaceID:        in.VerifiedWorkspaceID,
		VerifiedComputerGeneration: in.VerifiedComputerGeneration,
		Access:                     in.Access,
		ProjectBoundCreateStatus:   in.ProjectBoundCreateStatus,
		Project:                    mapRoot(in.Project),
		Writer:                     mapRoot(in.Writer),
	}
	if in.Effort != nil {
		value := *in.Effort
		out.Effort = &value
	}
	if in.Followup != nil {
		out.Followup = &Followup{Kind: in.Followup.Kind, Protocol: in.Followup.Protocol, BaseSchemaSHA256: in.Followup.BaseSchemaSHA256, SchemaSHA256: in.Followup.SchemaSHA256}
	}
	return out
}
