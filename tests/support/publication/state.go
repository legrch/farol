// Package publication reads a root through its public operations.
package publication

import "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"

// State borrows the caller's gates. A test that changes a fence must hold
// the same lock as the publication's owner.
type State struct {
	publication.Fixture
	root *publication.Capability
}

func Of(root *publication.Capability) State {
	return State{Fixture: publication.FixtureOf(root), root: root}
}

func (s State) Revision() uint64           { return s.Fence().Revision }
func (s State) Active() bool               { return s.Fence().Active }
func (s State) Exhausted() bool            { return s.Fence().Exhausted }
func (s State) Unknown() bool              { return s.root.Unknown() }
func (s State) Retiring() bool             { return s.root.Retiring() }
func (s State) Inactive(fence uint64) bool { return s.root.Inactive(fence) }
func (s State) Activate(fence uint64) error {
	return s.root.Commit(fence, true, nil)
}

func (s State) Withdraw() (uint64, error) { return s.root.Withdraw() }
