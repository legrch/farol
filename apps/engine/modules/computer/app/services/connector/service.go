// Package connector ends the connector sessions of one backend.
package connector

// Deps bind the slots to their lifetime cancellation and bounded shutdown.
type Deps[T any] struct {
	Slots    []*T
	Cancel   func(*T)
	Settle   func(*T) error
	CloseLog func()
}

type Service struct {
	cancel   []func()
	settle   []func() error
	closeLog func()
}

// New binds only the slots that finished construction.
func New[T any](deps Deps[T]) *Service {
	s := &Service{closeLog: deps.CloseLog}
	for _, slot := range deps.Slots {
		if slot != nil {
			s.cancel = append(s.cancel, func() { deps.Cancel(slot) })
			s.settle = append(s.settle, func() error { return deps.Settle(slot) })
		}
	}
	return s
}
