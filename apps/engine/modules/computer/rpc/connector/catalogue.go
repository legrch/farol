package connector

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var cataloguing = invocation.Call[wire.ComputerConnectorCatalogueVerify, *computerv1.ConnectorVerificationState]{
	Request: "ComputerConnectorCatalogueVerify", Response: "ComputerConnectorVerificationState", Ended: ended[wire.ComputerConnectorCatalogueVerify],
}

// VerifyCatalogue answers the challenge of the socket's own slot where no folder
// is approved.
func (s *Server) VerifyCatalogue(ctx context.Context, in *computerv1.ConnectorCatalogueVerify) (*computerv1.ConnectorVerificationState, error) {
	return s.verify(ctx, service.VerifyCommand{Catalogue: true, Challenge: in.GetChallenge(), CallID: in.GetCallId()})
}
