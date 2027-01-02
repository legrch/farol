// Package connector ends the connector sessions of one backend.
package connector

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Deps binds each slot to its own cancellation and settlement.
type Deps[T any] struct {
	Slots     []*T
	Lifetimes capabilityport.Lifetimes[T]
	Log       capabilityport.LogCloser
}

type Service[T any] struct {
	slots     []*T
	lifetimes capabilityport.Lifetimes[T]
	log       capabilityport.LogCloser
}

// New keeps the constructed slots in launch order.
func New[T any](deps Deps[T]) *Service[T] {
	s := &Service[T]{
		lifetimes: deps.Lifetimes,
		log:       deps.Log,
	}
	for _, slot := range deps.Slots {
		if slot != nil {
			s.slots = append(s.slots, slot)
		}
	}
	return s
}
