package child

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

// Only a child that can be named is read for a task.
func TestOwedReadsOnlyTheNamedChild(t *testing.T) {
	root := profile.Root{
		Path:      "/fixture/task",
		ProfileID: "profile",
	}
	var asked []profile.Root
	unfinished := func(r profile.Root) bool { asked = append(asked, r); return true }
	child := &childDouble{
		roots: []profile.Root{root, {}},
		errs:  []error{nil, errors.New("gone")},
	}
	owed := Owed(child, unfinished)
	if child.reads != 0 {
		t.Fatal("read before it was asked")
	}
	var absent *childDouble
	if !owed() || owed() || Owed(absent, unfinished)() || !slices.Equal(asked, []profile.Root{root}) {
		t.Fatal(asked)
	}
}
