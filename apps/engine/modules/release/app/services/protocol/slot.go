package protocol

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
)

type BuildSlotBindingQuery struct{}

// BuildSlotBindingResult has nil Bytes for a request without installLocation.
type BuildSlotBindingResult struct{ Bytes []byte }

// BuildSlotBinding returns expected bytes only. Nil bytes preserve the original
// legacy request's absent installLocation field; explicit legacy/shared requests
// require their exact operation-slot record. The existing owner must observe
// that record through its borrowed physical directory at every effect fence.
func (s *Service) BuildSlotBinding(ctx context.Context, _ BuildSlotBindingQuery) (*BuildSlotBindingResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	if s.request.InstallLocation == nil {
		if ctx.Err() != nil {
			return nil, failure("canceled")
		}
		return &BuildSlotBindingResult{}, nil
	}
	if s.slot == nil {
		return nil, internal()
	}
	value := client.HelperSlotBinding{OperationID: s.request.OperationID, InstallLocation: *s.request.InstallLocation, Source: s.request.Source, Target: s.request.Target}
	data, err := s.slot.SlotBinding(value)
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	if err != nil {
		if err == client.ErrHelperSize {
			return nil, failure("slot_binding_invalid")
		}
		return nil, internal()
	}
	if len(data) < 1 || len(data) > 8192 {
		return nil, failure("slot_binding_invalid")
	}
	captured := append([]byte(nil), data...)
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	return &BuildSlotBindingResult{Bytes: captured}, nil
}
