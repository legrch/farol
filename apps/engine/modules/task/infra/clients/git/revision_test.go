//go:build darwin || linux

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestRevisionsTellAReftableRepositoryApart(t *testing.T) {
	refused := func(t *testing.T, project string) {
		t.Helper()
		got, err := Client{}.Head(context.Background(), rootOf(t, project, project))
		if got != "" || !errors.Is(err, errReftable) || !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal("not told apart", got, err)
		}
	}
	// Ref files that look whole beside the tables say nothing.
	project := newRepository(t)
	if err := os.Mkdir(filepath.Join(project, ".git", "reftable"), 0700); err != nil {
		t.Fatal(err)
	}
	refused(t, project)

	t.Run("made by Git", func(t *testing.T) {
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := attempt(base, "init", "-q", "-b", "main", "--ref-format=reftable", "project"); err != nil {
			t.Skip("this Git writes no reftable: ", err)
		}
		made := filepath.Join(base, "project")
		run(t, made, "commit", "-q", "--allow-empty", "-m", "one")
		refused(t, made)
	})
}
