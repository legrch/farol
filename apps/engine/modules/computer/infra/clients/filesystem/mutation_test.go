//go:build darwin || linux

package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestRepositoryConfigNativeOrdinaryReadCreateEdit(t *testing.T) {
	d, home, repo := repositoryConfigNativeFixture(t)
	d.Root = repo // Keep the independently measured approved ancestor.
	w, m := New(home), newMutable(t, home)
	for _, path := range []string{".npmrc", "nested/.NPMRC"} {
		before := "repository-marker=before\n"
		receipt, err := m.Mutate(context.Background(), repositoryConfigNativeMutation(d, mutation.Write{
			RelativePath: path,
			Content:      before,
		}))
		if err != nil || receipt == nil {
			t.Fatal("repository config creation refused", err)
		}
		read, err := w.Read(context.Background(), clientport.ReadParams{
			Workspace:    d,
			RelativePath: path,
		})
		if err != nil || read.Text != before {
			t.Fatal("repository read failed", err)
		}
		listed, err := w.List(context.Background(), clientport.ListParams{
			Workspace:    d,
			RelativePath: filepath.Dir(path),
		})
		if err != nil || !slices.Contains(listed.Entries, filepath.Base(path)) {
			t.Fatal("repository config not listed", err)
		}
		searched, err := w.Search(context.Background(), clientport.SearchParams{
			Workspace:    d,
			RelativePath: path,
			Pattern:      "repository-marker",
		})
		if err != nil || len(searched.Matches) != 1 || searched.Matches[0].Path != path {
			t.Fatal("repository config not searched", err)
		}
		receipt, err = m.Mutate(context.Background(), repositoryConfigNativeMutation(d, mutation.Edit{
			RelativePath:   path,
			ExpectedSHA256: read.SHA256,
			Edits: []mutation.TextEdit{{
				OldText: "before",
				NewText: "after",
			}},
		}))
		if err != nil || receipt == nil {
			t.Fatal("repository config edit refused", err)
		}
		read, err = w.Read(context.Background(), clientport.ReadParams{
			Workspace:    d,
			RelativePath: path,
		})
		if err != nil || read.Text != "repository-marker=after\n" {
			t.Fatal("repository config edit not retained", err)
		}
	}
}

// The stores of the agents follow the owner's approval, below the home folder
// and as roots of their own. The home is synthetic.
func TestAgentStoresNativeReadListSearchCreateEdit(t *testing.T) {
	for _, name := range []string{".codex", ".claude"} {
		for _, direct := range []bool{false, true} {
			t.Run(name+"/"+strconv.FormatBool(direct), func(t *testing.T) {
				d := rootfixture.Descriptor(t)
				w, m := New(d.Root), newMutable(t, d.Root)
				if err := os.Mkdir(filepath.Join(d.Root, name), 0700); err != nil {
					t.Fatal(err)
				}
				rootfixture.Put(t, d, name+"/marker.txt", []byte("marker before\n"))
				folder, prefix := name, name+"/"
				if direct {
					d.Root = filepath.Join(d.Root, name)
					folder, prefix = ".", ""
				}
				path := prefix + "marker.txt"
				read, err := w.Read(context.Background(), clientport.ReadParams{
					Workspace:    d,
					RelativePath: path,
				})
				if err != nil || read.Text != "marker before\n" {
					t.Fatal("read", err)
				}
				listed, err := w.List(context.Background(), clientport.ListParams{
					Workspace:    d,
					RelativePath: folder,
				})
				if err != nil || !slices.Equal(listed.Entries, []string{"marker.txt"}) {
					t.Fatal("list", listed, err)
				}
				found, err := w.Search(context.Background(), clientport.SearchParams{
					Workspace:    d,
					RelativePath: ".",
					Pattern:      "marker",
				})
				if err != nil || len(found.Matches) != 1 || found.Matches[0].Path != path {
					t.Fatal("search", found, err)
				}
				edit := mutation.Edit{
					RelativePath:   path,
					ExpectedSHA256: read.SHA256,
					Edits: []mutation.TextEdit{{
						OldText: "before",
						NewText: "after",
					}},
				}
				for _, op := range []mutation.Operation{mutation.Write{RelativePath: prefix + "new.txt", Content: "new"}, edit} {
					if _, err := m.Mutate(context.Background(), repositoryConfigNativeMutation(d, op)); err != nil {
						t.Fatal(op.Kind(), err)
					}
				}
				d.DeniedPaths = []string{path}
				if _, err = w.Read(context.Background(), clientport.ReadParams{
					Workspace:    d,
					RelativePath: path,
				}); err == nil {
					t.Fatal("an excluded file was read")
				}
				edit.ExpectedSHA256 = digest.Of([]byte("marker after\n"))
				_, err = m.Mutate(context.Background(), repositoryConfigNativeMutation(d, edit))
				rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
			})
		}
	}
}

// newMutable is the writer of a grant that names no file policy.
func newMutable(t testing.TB, home string) *Mutable {
	t.Helper()
	m, err := NewMutableWithFilePolicy(home, authority.LegacyProtectedFiles)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
