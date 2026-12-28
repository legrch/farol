package mutation

import (
	"context"

	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var removing = invocation.Call[wire.ComputerConnectorRemove, *computerv1.ConnectorMutationResponse]{
	Request: "ComputerConnectorRemove", Response: "ComputerConnectorMutationResponse", Ended: ended[wire.ComputerConnectorRemove],
}

// Remove removes one file.
func (s *Server) Remove(ctx context.Context, in *computerv1.ConnectorRemove) (*computerv1.ConnectorMutationResponse, error) {
	return s.mutate(ctx, in.GetExecution(), in.GetCallId(), in.GetWorkspaceId(),
		mutationct.Remove{RelativePath: in.GetRelativePath(), ExpectedSHA256: in.GetExpectedSha256()})
}
