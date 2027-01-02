package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The store of a repository sorts first by name. It is searched last, so that
// it cannot fill the result before the sources are read.
func TestSearchNativeGitIsSearchedLast(t *testing.T) {
	d := fixture(t)
	d.FilePolicy = authority.RootScopedFiles
	w, err := NewWithFilePolicy(d.Root+"-home", authority.RootScopedFiles)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".git", "repo", "repo/.GIT"} {
		if err := os.Mkdir(filepath.Join(d.Root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{".git/notes", "repo/.GIT/notes", "repo/src.md", "z.md"} {
		put(t, d, name, []byte("hit"))
	}
	search := func(selected, want string, limited, scanned bool) {
		t.Helper()
		out, err := w.Search(context.Background(), clientport.SearchRequest{
			Workspace:    d,
			RelativePath: selected,
			Pattern:      "hit",
		})
		if err != nil || found(out) != want || out.ResultLimited != limited || out.ScanLimited != scanned {
			t.Fatalf("search of %q: %+v %v", selected, out, err)
		}
	}
	search(".", "repo/src.md,z.md,.git/notes,repo/.GIT/notes", false, false)
	search("repo", "repo/src.md,repo/.GIT/notes", false, false)
	search(".git", ".git/notes", false, false)
	// A change in a store searched last drops that store's matches only.
	age(t, d, ".git")
	onRead(w, 3, func() { put(t, d, ".git/index.lock", []byte("x")) })
	search(".", "repo/src.md,z.md,repo/.GIT/notes", false, true)
	w.afterRead = nil
	put(t, d, ".git/notes", []byte(strings.Repeat("hit\n", searchMatches+20)))
	out, err := w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "hit",
	})
	if err != nil || len(out.Matches) != searchMatches || !out.ResultLimited || out.Matches[0].Path != "repo/src.md" || out.Matches[1].Path != "z.md" {
		t.Fatalf("a repository's store filled the result: %+v %v", out, err)
	}
}
