package scan

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
	"github.com/legrch/farol/tests/support/rootfixture"
)

// The store sorts first by name and is read after the sources.
func TestSearchNativeStoresAreWalkedAfterTheSources(t *testing.T) {
	d := rootfixture.Descriptor(t)
	d.FilePolicy = authority.RootScopedFiles
	if err := os.Mkdir(filepath.Join(d.Root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, ".git/notes", []byte("hit"))
	rootfixture.Put(t, d, "z.md", []byte("hit"))
	p, err := policy.Parse(d.Root+"-home", authority.RootScopedFiles, d)
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := walk.OpenedRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(root)
	s := pureSearch(t, "hit")
	s.Root, s.Policy = root, p
	if err := s.Directory(root, nil, nil, 0); err != nil || found(s.Result) != "z.md,.git/notes" {
		t.Fatalf("%+v %v", s.Result, err)
	}
}
