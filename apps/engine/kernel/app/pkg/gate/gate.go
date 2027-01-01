// Package gate provides a passive lock and helpers for waiting on completion
// signals in application code.
package gate

// Gate is a lock whose holder reaches the state it guards.
type Gate interface {
	Lock()
	Unlock()
}

// Lock is a Gate that is held by filling it. A holder that must not wait tries
// it in a select.
type Lock chan struct{}

// New makes a lock that is free.
func New() Lock {
	return make(Lock, 1)
}

func (l Lock) Lock() {
	l <- struct{}{}
}

func (l Lock) Unlock() {
	<-l
}
