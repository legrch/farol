package registry

import (
	"context"

	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var admitting = altered[wire.Empty]()

// Admit adds an idle task.
func (s *Server) Admit(ctx context.Context, _ *chatv1.RegistryAdmit) (*chatv1.RegistryChange, error) {
	result, err := s.tasks.Admit(ctx, registrysvc.AdmitCommand{})
	if err != nil {
		return nil, err
	}
	return change(result.Change), nil
}
