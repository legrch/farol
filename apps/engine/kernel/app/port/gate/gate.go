// Package gate is the passive lock that the application layers of the modules
// share.
package gate

// Gate is a lock whose holder reaches the state it guards.
type Gate interface {
	Lock()
	Unlock()
}
