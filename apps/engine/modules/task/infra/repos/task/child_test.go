package task

import (
	"errors"
	"slices"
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
			got, err := OpenChild(c.bound, "profile", &child, func(seen profile.Root) (*journalDouble, error) {
				if seen != root {
					t.Fatal("another child opened", seen)
				}
				if c.open != nil {
					return nil, c.open
				}
				return journal, nil
			}, refusals)
			var failure *profilesvc.Failure
			if got != nil || !errors.As(err, &failure) || failure.Code != c.code {
				t.Fatal(got, err)
			}
			if child.reads != c.reads || journal.closes != c.closes || errors.Is(err, broken) != (c.joined != nil) {
				t.Fatal("changed child kept its journal or lost an error", child.reads, journal.closes, err)
			}
			// Only the plain failure answers whether it refused.
			if _, plain := err.(*profilesvc.Failure); plain == (c.joined != nil) {
				t.Fatalf("%T %v", err, err)
			}
		})
	}
	var absent *childDouble
	if _, err := OpenChild(true, "profile", absent, func(profile.Root) (*journalDouble, error) {
		t.Fatal("absent child opened")
		return nil, nil
	}, refusals); err == nil {
		t.Fatal("absent child admitted")
	}
	journal := &journalDouble{}
	child := &childDouble{roots: []profile.Root{root, root}, errs: []error{nil, nil}}
	got, err := OpenChild(true, "profile", child, func(profile.Root) (*journalDouble, error) { return journal, nil }, refusals)
	if err != nil || got != journal || journal.closes != 0 {
		t.Fatal(got, err)
	}
}

// Only a child that can be named is read for a task.
func TestOwedReadsOnlyTheNamedChild(t *testing.T) {
	root := profile.Root{Path: "/fixture/task", ProfileID: "profile"}
	var asked []profile.Root
	unfinished := func(r profile.Root) bool { asked = append(asked, r); return true }
	child := &childDouble{roots: []profile.Root{root, {}}, errs: []error{nil, errors.New("gone")}}
	owed := Owed(child, unfinished)
	if child.reads != 0 {
		t.Fatal("read before it was asked")
	}
	var absent *childDouble
	if !owed() || owed() || Owed(absent, unfinished)() || !slices.Equal(asked, []profile.Root{root}) {
		t.Fatal(asked)
	}
}

func TestRemainingLooksOnlyAtAChildThatCanBeNamed(t *testing.T) {
	root := profile.Root{Path: "/fixture/task", ProfileID: "profile"}
	for serves, unread := range map[bool]string{false: "none", true: "unknown"} {
		var asked []profile.Root
		look := func(r profile.Root) (unfinished, ever, whole bool) { asked = append(asked, r); return true, true, true }
		child := &childDouble{roots: []profile.Root{root, {}}, errs: []error{nil, errors.New("gone")}}
		on := !serves
		current := func() bool { return on }
		remaining := Remaining(child, look, current)
		on = serves // Known only once the start composed the handoff.
		var absent *childDouble
		if first, gone, none := remaining(), remaining(), Remaining(absent, look, current)(); first != "some" || gone != unread || none != unread || !slices.Equal(asked, []profile.Root{root}) {
			t.Fatal(serves, first, gone, none, asked)
		}
	}
}

// A journal that does not show everything holds an update back only where the run
// serves the handoff, or where a task was handed off before.
func TestRemainingIsUnsureOnlyWhereTheHandoffWasUsed(t *testing.T) {
	for name, tc := range map[string]struct {
		unfinished, ever, whole bool
		off, on                 string
	}{
		"no task, or no journal":      {whole: true, off: "none", on: "none"},
		"all at their end":            {ever: true, whole: true, off: "none", on: "none"},
		"one unfinished":              {unfinished: true, ever: true, whole: true, off: "some", on: "some"},
		"one unfinished, not settled": {unfinished: true, ever: true, off: "some", on: "some"},
		"handed off before":           {ever: true, off: "unknown", on: "unknown"},
		"cannot be read":              {off: "none", on: "unknown"},
	} {
		look := func(profile.Root) (unfinished, ever, whole bool) { return tc.unfinished, tc.ever, tc.whole }
		for serves, want := range map[bool]string{false: tc.off, true: tc.on} {
			child := &childDouble{roots: []profile.Root{{}}, errs: []error{nil}}
			if got := Remaining(child, look, func() bool { return serves })(); got != want {
				t.Error(name, serves, got)
			}
		}
	}
}

func TestMissingSeesATypedNil(t *testing.T) {
	var typedNil *childDouble
	var nilMap map[string]int
	var nilFunc func()
	for _, v := range []any{nil, typedNil, nilMap, nilFunc, []int(nil), (chan int)(nil)} {
		if !Missing(v) {
			t.Fatalf("missing value %#v admitted", v)
		}
	}
	if Missing(0) || Missing(&childDouble{}) {
		t.Fatal("present value refused")
	}
}
