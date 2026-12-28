package mutation

import (
	"context"

	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var editing = invocation.Call[wire.ComputerConnectorEdit, *computerv1.ConnectorMutationResponse]{
	Request: "ComputerConnectorEdit", Response: "ComputerConnectorMutationResponse", Ended: ended[wire.ComputerConnectorEdit],
}

// maximumEdits is how many texts one edit may replace.
const maximumEdits = 256

// Edit replaces texts of one file.
func (s *Server) Edit(ctx context.Context, in *computerv1.ConnectorEdit) (*computerv1.ConnectorMutationResponse, error) {
	if len(in.GetEdits()) == 0 || len(in.GetEdits()) > maximumEdits {
		return nil, errRequest
	}
	edits := make([]mutationct.TextEdit, len(in.GetEdits()))
	for i, v := range in.GetEdits() {
		edits[i] = mutationct.TextEdit{OldText: v.GetOldText(), NewText: v.GetNewText()}
	}
	return s.mutate(ctx, in.GetExecution(), in.GetCallId(), in.GetWorkspaceId(),
		mutationct.Edit{RelativePath: in.GetRelativePath(), ExpectedSHA256: in.GetExpectedSha256(), Edits: edits})
}
