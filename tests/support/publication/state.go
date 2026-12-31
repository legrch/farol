// Package publication reads a root through its public operations.
package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// State borrows the caller's gates. A test that changes a fence must hold
// the same lock as the publication's owner.
type State struct {
	publication.Fixture
	root *publication.Capability
}

func Of(root *publication.Capability) State {
	return State{Fixture: publication.FixtureOf(root), root: root}
}

// current is the root's state as a currentness check reads it, under the fence
// and state gates: a caller of Revision, Active or Exhausted holds neither.
func (s State) current() (state rules.Current) {
	_ = s.root.WithCurrent(context.Background(), func(held rules.Current) error {
		state = held
		return nil
	})
	return state
}

func (s State) Revision() uint64           { return s.current().Revision }
func (s State) Active() bool               { return s.current().Active }
func (s State) Exhausted() bool            { return s.current().Exhausted }
func (s State) Unknown() bool              { return s.root.Unknown() }
func (s State) Retiring() bool             { return s.root.Retiring() }
func (s State) Inactive(fence uint64) bool { return s.root.Inactive(fence) }
func (s State) Activate(fence uint64) error {
	return s.root.Commit(fence, true, nil)
}

func (s State) Withdraw() (uint64, error) { return s.root.Withdraw() }
