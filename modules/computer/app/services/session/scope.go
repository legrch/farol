package session

import "context"

// Scope is one held admission of a Service for the connector code that has
// not moved into the Service yet: the health and polling handlers. Its
// methods read slot state; they exist only on a Scope obtained from Enter,
// so holding one proves the caller holds the admission. A Scope used after
// Leave panics.
//
// Scope is temporary: it is removed when the handlers become module adapters
// over Service operations (P6).
type Scope[A any] struct {
	s    *Service[A]
	left bool
}

// Enter takes the Service's one admission and returns its Scope. A nil or
// ended context, or one that ends while waiting, is refused with the Service's
// refusal.
func Enter[A any](ctx context.Context, s *Service[A]) (*Scope[A], error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	return &Scope[A]{s: s}, nil
}

// Leave releases the admission. A second Leave panics.
func (c *Scope[A]) Leave() {
	c.held()
	c.left = true
	c.s.admission.Leave()
}

func (c *Scope[A]) held() *Service[A] {
	if c.left {
		panic("session: scope used after Leave")
	}
	return c.s
}

// Current is the current slot, nil when there is none.
func (c *Scope[A]) Current() *Slot[A] { return c.held().current }

// Closed is the origin of the last successful Close, if it is still kept.
func (c *Scope[A]) Closed() (Closed[A], bool) {
	s := c.held()
	if s.closed == nil {
		return Closed[A]{}, false
	}
	return *s.closed, true
}

// SameClosed reports that origin is still the kept closed origin.
func (c *Scope[A]) SameClosed(origin Closed[A]) bool {
	s := c.held()
	return s.closed != nil && s.closed.sequence == origin.sequence
}
