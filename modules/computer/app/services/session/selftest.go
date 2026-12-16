package session

import "context"

// SelfTestSlotQuery asks for the slot a self-test request runs against.
type SelfTestSlotQuery struct{}

// SelfTestSlotResult is the current slot's handle.
type SelfTestSlotResult struct {
	Slot SlotHandle
}

// SelfTestSlot is the current slot when it is usable: one that is neither
// closing nor startup-uncertain. A self-test request names no slot, so it
// always runs against the slot current when it arrives. The admission is
// released on return; the caller's later steps confirm the slot again where
// they reach IO.
func (s *Service[A, D]) SelfTestSlot(ctx context.Context, _ SelfTestSlotQuery) (*SelfTestSlotResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	if s.current == nil || s.current.closing || s.current.startupUncertain {
		return nil, s.unavailable()
	}
	return &SelfTestSlotResult{Slot: s.current}, nil
}
