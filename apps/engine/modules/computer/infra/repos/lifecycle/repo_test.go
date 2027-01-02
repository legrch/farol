//go:build darwin || linux

package lifecycle

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func fixture(t *testing.T) *Repo {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	repo, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestNewTakesAnAbsoluteRoot(t *testing.T) {
	for _, root := range []string{"", "relative", "/a\x00b"} {
		if _, err := New(root); !errors.Is(err, domain.ErrLifecycleRoot) {
			t.Errorf("%q: %v", root, err)
		}
	}
}

func TestEnsureRefusesARootOthersReachOrReachedThroughALink(t *testing.T) {
	repo := fixture(t)
	if err := repo.EnsureDirectory(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(repo.root, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := repo.EnsureDirectory(); !errors.Is(err, domain.ErrLifecycleUnsafe) {
		t.Fatal(err)
	}
	if err := os.Chmod(repo.root, 0o700); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(fixture(t).root, "link")
	if err := os.Symlink(repo.root, linked); err != nil {
		t.Fatal(err)
	}
	through, err := New(linked)
	if err != nil {
		t.Fatal(err)
	}
	if err := through.EnsureDirectory(); !errors.Is(err, domain.ErrLifecycleUnsafe) {
		t.Fatal(err)
	}
}

func TestListingsAndIdentity(t *testing.T) {
	repo := fixture(t)
	if fenced, err := repo.ListFences(); err != nil || len(fenced) != 0 {
		t.Fatal(fenced, err)
	}
	if _, err := repo.ListMarkers(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := repo.EnsureDirectory(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"b", "a"} {
		if _, err := repo.CreateMarker(name); err != nil {
			t.Fatal(err)
		}
	}
	if names, err := repo.ListMarkers(); err != nil || !slices.Equal(names, []string{"a", "b"}) {
		t.Fatal(names, err)
	}
	first, err := repo.NewIdentity()
	second, again := repo.NewIdentity()
	v4 := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if err != nil || again != nil || first == second || !v4.MatchString(first) {
		t.Fatal(first, second, err, again)
	}
}

func TestLocalRootHasItsOwnMarkers(t *testing.T) {
	state := t.TempDir()
	root := LocalRoot(state)
	if root != filepath.Join(state, "secure-mcp-claude", "computer-authority") {
		t.Fatal(root)
	}
	if _, err := New(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Dir(root)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("construction touched the local root", err)
	}
}

func TestTheLaunchRootOfAStateDirectory(t *testing.T) {
	if got := Root("/state"); got != "/state/secure-mcp-connector/computer-authority" {
		t.Fatal(got)
	}
}
