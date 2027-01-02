package registry

import (
	"context"

	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var admitting = altered[wire.Empty]()

// Admit adds an idle task.
func (s *Server) Admit(ctx context.Context, _ *chat.RegistryAdmit) (*chat.RegistryChange, error) {
	result, err := s.tasks.AdmitTask(ctx)
	if err != nil {
		return nil, err
	}
	return change(result.Change), nil
}
