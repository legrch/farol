package child

import (
	"errors"
	"testing"

	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/profile"
)

// refusals are those of the lifetime, as composition gives them.
var refusals = Refusals{Refuse: profilesvc.Refuse, Classify: profilesvc.RuntimeFailure}

type childDouble struct {
	roots []profile.Root
	errs  []error
	reads int
}

func (c *childDouble) TaskRoot() (profile.Root, error) {
	n := c.reads
	c.reads++
	return c.roots[n], c.errs[n]
}

type journalDouble struct {
	closes int
	err    error
}

func (c *journalDouble) Close() error { c.closes++; return c.err }

// refused is a composition refusal: its text is its code.
type refused interface {
	error
	Refused() bool
}

func TestOpenChildComparesTheChildBeforeAndAfterOpening(t *testing.T) {
	root := profile.Root{Path: "/fixture/task", ProfileID: "profile", Device: 1, Inode: 2, OwnerUID: 3}
	moved := root
	moved.Inode++
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		bound  bool
		child  childDouble
		open   error
		code   string
		reads  int
		closes int
		joined error
	}{
		"unbound":    {false, childDouble{}, nil, "TASK_RUNTIME_INPUT_INVALID", 0, 0, nil},
		"unreadable": {true, childDouble{roots: []profile.Root{root}, errs: []error{broken}}, nil, "TASK_RUNTIME_OWNER_UNAVAILABLE", 1, 0, nil},
		"crossed":    {true, childDouble{roots: []profile.Root{{ProfileID: "other"}}, errs: []error{nil}}, nil, "TASK_RUNTIME_OWNER_UNAVAILABLE", 1, 0, nil},
		"unknown":    {true, childDouble{roots: []profile.Root{root}, errs: []error{nil}}, task.ErrUnknown, "TASK_RUNTIME_OUTCOME_UNKNOWN", 1, 0, nil},
		"moved":      {true, childDouble{roots: []profile.Root{root, moved}, errs: []error{nil, nil}}, nil, "TASK_RUNTIME_OWNER_UNAVAILABLE", 2, 1, broken},
		"lost":       {true, childDouble{roots: []profile.Root{root, root}, errs: []error{nil, broken}}, nil, "TASK_RUNTIME_OWNER_UNAVAILABLE", 2, 1, broken},
		// A journal that was released leaves a plain refusal behind.
		"released": {true, childDouble{roots: []profile.Root{root, moved}, errs: []error{nil, nil}}, nil, "TASK_RUNTIME_OWNER_UNAVAILABLE", 2, 1, nil},
	} {
		t.Run(name, func(t *testing.T) {
			journal := &journalDouble{err: c.joined}
			child := c.child
			got, err := Open(c.bound, "profile", &child, func(seen profile.Root) (*journalDouble, error) {
				if seen != root {
					t.Fatal("another child opened", seen)
				}
				if c.open != nil {
					return nil, c.open
				}
				return journal, nil
			}, refusals)
			var refusal refused
			if got != nil || !errors.As(err, &refusal) || refusal.Error() != c.code {
				t.Fatal(got, err)
			}
			if child.reads != c.reads || journal.closes != c.closes || errors.Is(err, broken) != (c.joined != nil) {
				t.Fatal("changed child kept its journal or lost an error", child.reads, journal.closes, err)
			}
			// Only the plain failure answers whether it refused.
			if _, plain := err.(refused); plain == (c.joined != nil) {
				t.Fatalf("%T %v", err, err)
			}
		})
	}
	var absent *childDouble
	if _, err := Open(true, "profile", absent, func(profile.Root) (*journalDouble, error) {
		t.Fatal("absent child opened")
		return nil, nil
	}, refusals); err == nil {
		t.Fatal("absent child admitted")
	}
	journal := &journalDouble{}
	child := &childDouble{roots: []profile.Root{root, root}, errs: []error{nil, nil}}
	got, err := Open(true, "profile", child, func(profile.Root) (*journalDouble, error) { return journal, nil }, refusals)
	if err != nil || got != journal || journal.closes != 0 {
		t.Fatal(got, err)
	}
}
