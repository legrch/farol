package task

import (
	"errors"
	"reflect"

	"github.com/legrch/farol/pkg/profile"
)

// Child is the qualified profile's fixed Task directory, read afresh on every
// call.
type Child interface {
	TaskRoot() (profile.Root, error)
}

// Missing reports an absent port, including a typed nil inside an interface.
func Missing(v any) bool {
	if v == nil {
		return true
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return r.IsNil()
	}
	return false
}

// Owed asks unfinished of the profile's Task child, when it is called. A child
// that cannot be named owes nothing.
func Owed(child Child, unfinished func(profile.Root) bool) func() bool {
	return func() bool {
		if Missing(child) {
			return false
		}
		root, err := child.TaskRoot()
		return err == nil && unfinished(root)
	}
}

// The three answers of Remaining.
const (
	remainingNone    = "none"
	remainingSome    = "some"
	remainingUnknown = "unknown"
)

// Remaining says whether a handed off task is unfinished, for what must not go on
// over one. look tells of the journal in the profile's Task child: whether such a
// task is there, whether any was ever handed off, and whether that is all there is
// to know. What is not all, or a child that cannot be named, is unknown only where
// serves says that this run turned the handoff on, or where a task was handed off
// before: elsewhere nothing tells that the handoff was ever used, and nothing is
// held back for it.
func Remaining(child Child, look func(profile.Root) (unfinished, ever, whole bool), serves func() bool) func() string {
	return func() string {
		var unfinished, ever, whole bool
		if !Missing(child) {
			if root, err := child.TaskRoot(); err == nil {
				unfinished, ever, whole = look(root)
			}
		}
		switch {
		case unfinished:
			return remainingSome
		case !whole && (ever || serves()):
			return remainingUnknown
		}
		return remainingNone
	}
}

// Refusals express what an opening fails with in the composition's vocabulary.
type Refusals struct {
	Refuse   func(code string) error
	Classify func(error) error
}

// OpenChild opens the journal of the selected profile's Task child and never
// creates a missing one. The child is read before and after opening: a journal
// over a child that changed is released and never used.
func OpenChild[J interface{ Close() error }](bound bool, profileID string, child Child, open func(profile.Root) (J, error), refusals Refusals) (journal J, err error) {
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
