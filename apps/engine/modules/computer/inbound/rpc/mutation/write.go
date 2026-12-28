package mutation

import (
	"context"

	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var writing = invocation.Call[wire.ComputerConnectorWrite, *computerv1.ConnectorMutationResponse]{
	Request: "ComputerConnectorWrite", Response: "ComputerConnectorMutationResponse", Ended: ended[wire.ComputerConnectorWrite],
}

// Write writes a whole file.
func (s *Server) Write(ctx context.Context, in *computerv1.ConnectorWrite) (*computerv1.ConnectorMutationResponse, error) {
	return s.mutate(ctx, in.GetExecution(), in.GetCallId(), in.GetWorkspaceId(),
		mutationct.Write{RelativePath: in.GetRelativePath(), Content: in.GetContent(), ExpectedSHA256: in.ExpectedSha256})
}
