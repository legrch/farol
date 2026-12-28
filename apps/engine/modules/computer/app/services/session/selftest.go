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
func (s *Service[A]) SelfTestSlot(ctx context.Context, _ SelfTestSlotQuery) (*SelfTestSlotResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	if s.current == nil || s.current.closing || s.current.startupUncertain {
		return nil, s.unavailable()
	}
	return &SelfTestSlotResult{Slot: s.current}, nil
}

// SelfTests is SelfTestSlot as composition hands it to the self-test: the slot
// itself, which this service alone hands out.
func SelfTests[A any](s *Service[A]) func(context.Context) (*Slot[A], error) {
	return func(ctx context.Context) (*Slot[A], error) {
		out, err := s.SelfTestSlot(ctx, SelfTestSlotQuery{})
		if err != nil {
			return nil, err
		}
		return out.Slot.(*Slot[A]), nil
	}
}
