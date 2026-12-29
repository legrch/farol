// Package publication reads a root through its public operations.
package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
)

// State borrows the caller's gates. A test that changes a fence must hold
// the same lock as the service.
type State struct {
	publication.Fixture
	root *publication.Service
}

func Of(root *publication.Service) State {
	return State{Fixture: publication.FixtureOf(root), root: root}
}

func (s State) fence() *publication.HeldResult {
	result, err := s.root.Held(context.Background(), publication.HeldQuery{Fence: true})
	if err != nil {
		panic(err)
	}
	return result
}

func (s State) Revision() uint64           { return s.fence().Revision }
func (s State) Active() bool               { return s.fence().Active }
func (s State) Exhausted() bool            { return s.fence().Exhausted }
func (s State) Unknown() bool              { return publication.Borrow(s.root).Unknown() }
func (s State) Retiring() bool             { return publication.Borrow(s.root).Retiring() }
func (s State) Inactive(fence uint64) bool { return publication.Borrow(s.root).Inactive(fence) }
func (s State) Activate(fence uint64) error {
	return publication.Borrow(s.root).Commit(fence, true, nil)
}

func (s State) Withdraw() (uint64, error) {
	out, err := s.root.Withdraw(context.Background(), publication.WithdrawCommand{})
	if err != nil {
		return 0, err
	}
	return out.Fence, nil
}
