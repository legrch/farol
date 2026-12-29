package session

import "context"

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
