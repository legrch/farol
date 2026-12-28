package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func (s *Ingress) serveCreate(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatCreate
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatCreate", &in) != nil {
		return envelope.InvalidRequest()
	}
	v, e := s.create(ctx, r.OperationID, in)
	return envelope.ShapedResult("ChatHandle", v, e)
}

func (s *Ingress) create(ctx context.Context, operation string, in wire.ChatCreate) (*wire.ChatHandle, error) {
	if !envelope.ValidID(operation) {
		return nil, turnsvc.ErrOperationRefused
	}
	out, err := s.turns.Create(ctx, turnsvc.CreateCommand{OperationID: operation, SessionID: in.SessionId, Previous: in.PreviousHandle, Prompt: in.Prompt, Required: controls(in.Required), Selection: chosen(in.Selection), Resolution: resolution(in.Resolution)})
	if err != nil {
		return nil, err
	}
	handle := wireHandle(out.Handle, out.Binding)
	return &handle, nil
}
