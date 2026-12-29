package host

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

type image struct {
	err   error
	asked func(capability.Image)
}

func (i image) Recheck(_ context.Context, told capability.Image) error {
	if i.asked != nil {
		i.asked(told)
	}
	return i.err
}

func TestResourcesAreNamedAndAPinnedCopyIsChecked(t *testing.T) {
	plain := &Resources{Executable: "/app/run", Directory: "/app/code"}
	pinned := &Resources{Executable: "/app/run", Directory: "/app/code", Pinned: true}
	named := ResourcesResult{Executable: "/app/run", Directory: "/app/code"}
	for name, row := range map[string]struct {
		told  *Resources
		owner *image
		want  ResourcesResult
	}{
		"none told":             {},
		"the running app":       {told: plain, want: named},
		"a copy and no owner":   {told: pinned},
		"a copy that changed":   {told: pinned, owner: &image{err: errors.New("changed")}},
		"a copy as it was":      {told: pinned, owner: &image{}, want: named},
		"a plain one unchecked": {told: plain, owner: &image{err: errors.New("changed")}, want: named},
	} {
		t.Run(name, func(t *testing.T) {
			dependencies := Dependencies{}
			if row.owner != nil {
				dependencies.Image = *row.owner
			}
			s := New(dependencies)
			push(t, s, 1, Snapshot{Resources: row.told})
			result, err := s.Resources(context.Background(), ResourcesQuery{})
			if (row.want == ResourcesResult{}) {
				if !errors.Is(err, errResources) {
					t.Fatal(result, err)
				}
				return
			}
			if err != nil || *result != row.want {
				t.Fatal(result, err)
			}
		})
	}
}

// The check is a call to another owner: nothing waits behind it.
func TestTheFactsAnswerWhileAnImageIsChecked(t *testing.T) {
	var s *Service
	var told capability.Image
	s = New(Dependencies{Program: "/app/code/farol", Image: image{asked: func(asked capability.Image) {
		told = asked
		push(t, s, 2, Snapshot{Quit: true})
		if !facts(t, s).Closed {
			t.Error("not closed")
		}
	}}})
	digest := strings.Repeat("d", 64)
	push(t, s, 1, Snapshot{Resources: &Resources{Executable: "/app/run", Directory: "/app/code", Pinned: true, Digest: digest}})
	if _, err := s.Resources(context.Background(), ResourcesQuery{}); err != nil {
		t.Fatal(err)
	}
	if told != (capability.Image{Directory: "/app/code", Executable: "/app/run", Digest: digest, Program: "/app/code/farol"}) {
		t.Fatal(told)
	}
}
