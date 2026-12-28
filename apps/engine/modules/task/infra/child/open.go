// Package child reads the Task directory of the qualified profile, for what is
// opened or asked there.
package child

import (
	"errors"

	"github.com/legrch/farol/pkg/profile"
)

// Child is the qualified profile's fixed Task directory, read afresh on every
// call.
type Child interface {
	TaskRoot() (profile.Root, error)
}

// Refusals express what an opening fails with in the composition's vocabulary.
type Refusals struct {
	Refuse   func(code string) error
	Classify func(error) error
}

// Open opens the journal of the selected profile's Task child and never
// creates a missing one. The child is read before and after opening: a journal
// over a child that changed is released and never used.
func Open[J interface{ Close() error }](bound bool, profileID string, child Child, open func(profile.Root) (J, error), refusals Refusals) (journal J, err error) {
	var none J
	if !bound || Missing(child) {
		return none, refusals.Refuse("TASK_RUNTIME_INPUT_INVALID")
	}
	root, err := child.TaskRoot()
	if err != nil || root.ProfileID != profileID {
		return none, refusals.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	journal, err = open(root)
	if err != nil {
		return none, refusals.Classify(err)
	}
	current, err := child.TaskRoot()
	if err != nil || current != root {
		refused := refusals.Refuse("TASK_RUNTIME_OWNER_UNAVAILABLE")
		// Joined with a failed release it no longer answers Refused, and reads as
		// unknown; a released journal leaves the plain refusal.
		if unreleased := journal.Close(); unreleased != nil {
			return none, errors.Join(refused, unreleased)
		}
		return none, refused
	}
	return journal, nil
}
