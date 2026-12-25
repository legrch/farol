//go:build darwin || linux

package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// sessions are the directories of fresh sessions under the profile's Chat root.
func (fx *fixture) sessions(t *testing.T) (names []string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(fx.profile, "chat"))
	must(t, err)
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "fresh-") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// A start removes the sessions of earlier starts in which nothing was said, as
// the product itself leaves them after a Quit and after a kill, and no other.
func TestAStartRemovesTheSessionsInWhichNothingWasSaid(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.start(t).kill(t)

	quit := fx.start(t)
	quit.ok("core.fresh.close", wire.CoreFreshClose{}, "close-fresh")
	quit.end(t)
	first := fx.sessions(t)
	if len(first) != 1 {
		t.Fatal("sessions after one start:", first)
	}

	killed := fx.start(t)
	second := fx.sessions(t)
	if len(second) != 1 || second[0] == first[0] {
		t.Fatal("the session of a Quit stayed:", first, second, fx.shape(t, first[0]))
	}
	killed.kill(t)

	// One that holds anything stays, start after start.
	kept := second[0]
	start := fx.start(t)
	third := fx.sessions(t)
	if len(third) != 1 || third[0] == kept {
		t.Fatal("the session of a killed engine stayed:", second, third, fx.shape(t, kept))
	}
	start.kill(t)
	must(t, os.WriteFile(filepath.Join(fx.profile, "chat", third[0], "chat", "note"), []byte("x"), 0600))
	for range 2 {
		fx.start(t).kill(t)
	}
	left := fx.sessions(t)
	if len(left) != 2 || !slices.Contains(left, third[0]) {
		t.Fatal("after a session that holds something:", third, left)
	}
}

// shape names what a session holds, for a failure to show.
func (fx *fixture) shape(t *testing.T, session string) (names []string) {
	t.Helper()
	root := filepath.Join(fx.profile, "chat", session)
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil {
			info, _ := entry.Info()
			names = append(names, strings.TrimPrefix(path, root)+" "+info.Mode().String())
		}
		return nil
	})
	return names
}
