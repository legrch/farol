package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var writing = invocation.Call[wire.ComputerConnectorWrite, *computer.ConnectorMutationResponse]{
	Response: "ComputerConnectorMutationResponse",
}

// Write writes a whole file.
func (s *Server) Write(ctx context.Context, in *computer.ConnectorWrite) (*computer.ConnectorMutationResponse, error) {
	return s.mutate(ctx, in.GetExecution(), in.GetCallId(), in.GetWorkspaceId(),
		mutation.Write{
			RelativePath:   in.GetRelativePath(),
			Content:        in.GetContent(),
			ExpectedSHA256: in.ExpectedSha256,
		})
}
