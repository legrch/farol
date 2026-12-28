package custody

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Attach records the proof of a check.
func (s *Server) Attach(ctx context.Context, in *computerv1.CustodyAttach) (*computerv1.CustodyAnswer, error) {
	var command service.AttachCommand
	if wanted := in.GetWanted(); wanted != nil {
		command.Wanted = &connector.Wanted{WorkspaceID: wanted.WorkspaceId}
	}
	if asked := in.GetScope(); asked != nil {
		held := scope(asked)
		command.Scope = &held
	}
	result, err := s.custody.Attach(ctx, command)
	if err != nil {
		return nil, err
	}
	return s.attached(ctx, *result)
}

// attached is the answer about one record, with the evidence where it is done.
func (s *Server) attached(ctx context.Context, result service.AttachResult) (*computerv1.CustodyAnswer, error) {
	out, err := s.answered(ctx, result.Outcome)
	if err != nil {
		return nil, err
	}
	if held := result.Evidence; held != nil {
		out.Evidence = &computerv1.CustodyEvidence{RuntimeGeneration: held.RuntimeGeneration, ComputerGeneration: held.ComputerGeneration,
			WorkspaceId: held.WorkspaceID, ChallengeSha256: held.ChallengeSHA256, ReceiptSha256: held.ReceiptSHA256}
	}
	return out, nil
}
