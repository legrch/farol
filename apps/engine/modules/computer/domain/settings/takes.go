package settings

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// OnlyTakes reports a candidate that only takes access away. The computer's name
// and the chosen Codex are published too and no comparison of approvals weighs
// them: the name stays, and the Codex stays or is forgotten, which takes a route
// to the owner's files and account whether or not a Task route stood on it.
// What the document itself shows as taken counts where the approvals cannot say
// it: a folder saved without its identity, commands with no folder left, more
// exclusions than one narrowing holds.
func OnlyTakes(before, candidate *document.Object) bool {
	if candidate.Text("computer.name") != before.Text("computer.name") || !sameChoice(before, candidate) {
		return false
	}
	if narrows(before, candidate) {
		return true
	}
	return Covers(before, candidate) && TakesAway(before, candidate)
}

// TakesAway reports a candidate that takes something away, whatever else it
// gives: of the approval, of the commands the owner chose, or the chosen Codex.
// The same document takes nothing, also where its exclusions are more than one
// narrowing holds, so that no comparison of approvals says so.
func TakesAway(before, candidate *document.Object) bool {
	if document.Same(before, candidate) {
		return false
	}
	forgets := before.At("nativeHosts.codex") != nil && candidate.At("nativeHosts.codex") == nil
	return forgets || fewerCommands(before, candidate) || !Covers(candidate, before)
}

// sameChoice reports that after chooses no other Codex than before: each member
// it holds of one is what before held, or dropped with what it proved.
func sameChoice(before, after *document.Object) bool {
	held, now := before.At("nativeHosts.codex"), after.At("nativeHosts.codex")
	if now == nil {
		return true
	}
	return held != nil && !slices.ContainsFunc(now.Keys(), func(name string) bool {
		return now.Get(name) != nil && !document.Same(held.Get(name), now.Get(name))
	})
}

// TakenByChoice reports that the owner's change of before takes something away by
// what he chose. A check that no longer stands for the changed document is none
// of that: it is lost with a rename too.
func TakenByChoice(before, candidate *document.Object) bool {
	if !TakesAway(before, candidate) {
		return false
	}
	left := Reduction{
		Before:  before,
		Lowered: candidate,
	}.left(before)
	return left == nil || TakesAway(before, left)
}

// left is what the reduction leaves of saved, nil where that cannot be said.
func (r Reduction) left(saved *document.Object) *document.Object {
	if r.Before == nil {
		return r.Lowered
	}
	left, err := r.Over(saved)
	if err != nil {
		return nil
	}
	return left
}

// Takes reports that the reduction still takes something away from saved.
func (r Reduction) Takes(saved *document.Object) bool {
	left := r.left(saved)
	return left == nil || TakesAway(saved, left)
}

// Same reports two reductions that take the same away, from what either was
// asked over.
func (r Reduction) Same(other Reduction) bool {
	if r.Lowered == nil || other.Lowered == nil {
		return r.Lowered == other.Lowered
	}
	if (r.Before == nil) != (other.Before == nil) {
		return false
	}
	return !slices.ContainsFunc([]*document.Object{r.Before, other.Before}, func(base *document.Object) bool {
		one, two := r.left(base), other.left(base)
		return one == nil || two == nil || TakesAway(one, two) || TakesAway(two, one)
	})
}
