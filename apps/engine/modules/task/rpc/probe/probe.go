package probe

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var checking = invocation.Call[wire.TaskCodexProbe, *taskv1.CodexProbeResponse]{
	Request: "TaskCodexProbe", Response: "TaskCodexProbeResponse", Ended: ended,
}

// Probe checks the named executable once.
func (s *Server) Probe(ctx context.Context, request *taskv1.CodexProbe) (*taskv1.CodexProbeResponse, error) {
	query := app.CheckQuery{Path: request.GetExecutablePath()}
	if expected := request.Expected; expected != nil {
		query.Expected = &codex.Expected{Path: expected.GetCanonicalPath(), SHA256: expected.GetSha256()}
	}
	result, err := s.checks.Check(ctx, query)
	if err != nil {
		return nil, err
	}
	if failed := result.Refused; failed != nil {
		return &taskv1.CodexProbeResponse{Status: "refused", Code: &failed.Code,
			Check: optional(failed.Detail), Version: optional(failed.Version)}, nil
	}
	return checked(result.Probed)
}
