//go:build darwin || linux

package registry

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// A save whose directory sync keeps failing leaves the new state visible and
// unproven, however often it is read back, until a sync succeeds.
func TestAVisibleStateIsNotStoredUntilItsDirectorySyncs(t *testing.T) {
	r, target := profile(t)
	must(t, save(r, background, state(1), stored, nil))
	var log []string
	broken := true
	inject(r, &log, map[string]func(int) error{stepSettle: func(int) error {
		if broken {
			return fault
		}
		return nil
	}}, nil)
	held := own(t, r)
	check(t, held.SaveRegistry(background, repoport.SaveRegistryParams{
		State: state(2),
		At:    stored,
		Hold:  nil,
	}), unsure)
	if got := content(t, target); string(got) != string(written(t, 2)) {
		t.Fatal("the new state is not visible")
	}
	previous := state(1)
	for range 3 {
		check(t, held.ConfirmRegistry(background, repoport.ConfirmRegistryParams{
			Next:     state(2),
			Previous: &previous,
		}), unsure)
	}
	broken = false
	check(t, held.ConfirmRegistry(background, repoport.ConfirmRegistryParams{
		Next:     state(2),
		Previous: &previous,
	}), saved)
}

func TestConfirmAnswersByWhatIsStored(t *testing.T) {
	previous, next := state(1), state(2)
	for name, c := range map[string]struct {
		disk     string
		previous *conversation.Stored
		want     answer
		synced   int
	}{
		"the new state":                {disk: "new", previous: &previous, want: saved, synced: 1},
		"the new state, no previous":   {disk: "new", want: saved, synced: 1},
		"the old state":                {disk: "old", previous: &previous, want: notSaved},
		"still nothing":                {want: notSaved},
		"the file is gone":             {previous: &previous, want: unsure},
		"a state nobody expected":      {disk: "other", previous: &previous, want: unsure},
		"something where nothing was":  {disk: "old", want: unsure},
		"a file that cannot be judged": {disk: "corrupt", previous: &previous, want: unsure},
	} {
		t.Run(name, func(t *testing.T) {
			r, target := profile(t)
			if c.disk != "" {
				data := map[string][]byte{
					"old":     written(t, 1),
					"new":     written(t, 2),
					"other":   written(t, 3),
					"corrupt": []byte("{"),
				}[c.disk]
				place(t, target, data)
			}
			var log []string
			inject(r, &log, nil, nil)
			check(t, own(t, r).ConfirmRegistry(background, repoport.ConfirmRegistryParams{
				Next:     next,
				Previous: c.previous,
			}), c.want)
			synced := 0
			for _, step := range log {
				if step == stepSettle {
					synced++
				}
			}
			if synced != c.synced {
				t.Fatal("synced", synced, "times")
			}
			if c.disk == "" {
				if _, err := os.Lstat(filepath.Join(filepath.Dir(target), fileName)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("confirm made a file", err)
				}
			}
		})
	}
}

// The same tasks at another revision, or other tasks at the same one, are not
// the state that was saved.
func TestStatesAreTheSameOnlyInEveryField(t *testing.T) {
	one, two := state(1), state(1)
	if !same(one, two) {
		t.Fatal("equal states differ")
	}
	two.Revision++
	if same(one, two) {
		t.Fatal("another revision")
	}
	two = state(1)
	two.Tasks[0].Pinned = true
	if same(one, two) || same(one, conversation.Stored{Revision: 1}) {
		t.Fatal("other tasks")
	}
}
