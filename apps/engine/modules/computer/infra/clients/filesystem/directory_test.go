package filesystem

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

type searchPureNames struct {
	names []string
}

func (n *searchPureNames) Readdirnames(count int) ([]string, error) {
	if len(n.names) == 0 {
		return nil, io.EOF
	}
	take := min(count, len(n.names))
	out := n.names[:take]
	n.names = n.names[take:]
	return out, nil
}
func TestSearchPureGlobalEntryBudget(t *testing.T) {
	s := pureSearch(t, "hit")
	s.entries = searchEntries - 2
	names, limited, err := s.names(&searchPureNames{names: []string{"b", "a"}})
	if err != nil || limited || len(names) != 2 || s.entries != searchEntries {
		t.Fatal("exact entry bound")
	}
	s = pureSearch(t, "hit")
	s.entries = searchEntries - 2
	names, limited, err = s.names(&searchPureNames{names: []string{"a", "b", "c"}})
	if err != nil || !limited || len(names) != 0 || s.entries != searchEntries {
		t.Fatal("overflow disclosed arbitrary subset")
	}
}

func TestSearchNativeCountsWhatItPassesOver(t *testing.T) {
	// The policy that walks .git, so that what is passed over there is met.
	d := fixture(t)
	d.FilePolicy = authority.RootScopedFiles
	w, err := NewWithFilePolicy(d.Root+"-home", authority.RootScopedFiles)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(d.Root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	put(t, d, "kept.md", []byte("hit"))
	put(t, d, "image.bin", []byte{0, 1, 2})
	put(t, d, "latin.txt", []byte{'h', 0xff})
	put(t, d, "large.log", nil)
	put(t, d, "twice.md", []byte("hit"))
	put(t, d, "private.bin", []byte{0})
	put(t, d, "skipped.bin", []byte{0})
	put(t, d, ".gitignore", []byte("skipped.bin\nignored-link\n*.tmp\n"))
	// Two names Farol does not take; .gitignore excludes one of them.
	put(t, d, "odd\x01.md", []byte("hit"))
	put(t, d, "odd\x01.tmp", []byte("hit"))
	// Git's own objects are not text and are nobody's missing files.
	put(t, d, ".git/object", []byte{0, 1})
	d.DeniedPaths = []string{"private.bin"}
	for _, step := range []error{
		os.Truncate(filepath.Join(d.Root, "large.log"), searchFileBytes+1),
		os.Link(filepath.Join(d.Root, "twice.md"), filepath.Join(d.Root, "again.md")),
		os.Symlink("kept.md", filepath.Join(d.Root, "link.md")),
		os.Symlink("kept.md", filepath.Join(d.Root, "ignored-link")),
		unix.Mkfifo(filepath.Join(d.Root, "pipe"), 0600),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	out, err := w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "hit",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := folder.Unshown{
		Links:     1,
		HardLinks: 2,
		Special:   1,
		Unnamed:   1,
		TooLarge:  1,
		NotText:   2,
	}
	if len(out.Matches) != 1 || !out.ScanLimited || out.Unshown != want {
		t.Fatalf("passed over: %d matches, %+v", len(out.Matches), out.Unshown)
	}
}

// A file or directory that the account cannot open, such as a container's data
// directory or a folder under macOS privacy protection, is one gap in the scan.
// It is not a refusal of every search above it.
func TestSearchNativeUnreadableEntriesAreSkipped(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission bits do not bind this account")
	}
	d := fixture(t)
	w := New(d.Root + "-home")
	for _, name := range []string{"closed", "listed", "open", "ignoring"} {
		if err := os.Mkdir(filepath.Join(d.Root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(t, d, "closed/inside.md", []byte("hit"))
	put(t, d, "listed/inside.md", []byte("hit"))
	put(t, d, "ignoring/.gitignore", []byte("unrelated\n"))
	put(t, d, "ignoring/kept.md", []byte("hit"))
	put(t, d, "locked.md", []byte("hit"))
	put(t, d, "open/visible.md", []byte("hit"))
	// "listed" can be listed but not entered.
	for name, mode := range map[string][2]os.FileMode{
		"closed":              {0, 0700},
		"listed":              {0444, 0700},
		"ignoring/.gitignore": {0, 0600},
		"locked.md":           {0, 0600},
	} {
		path := filepath.Join(d.Root, name)
		if err := os.Chmod(path, mode[0]); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, mode[1]) })
	}
	out, err := w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "hit",
	})
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, match := range out.Matches {
		found = append(found, match.Path)
	}
	if strings.Join(found, ",") != "ignoring/kept.md,open/visible.md" || !out.ScanLimited || out.ResultLimited {
		t.Fatalf("unreadable entries: %v %+v", found, out)
	}
	// What the request names itself is still refused.
	for _, name := range []string{"closed", "listed", "locked.md"} {
		_, err := w.Search(context.Background(), clientport.SearchRequest{
			Workspace:    d,
			RelativePath: name,
			Pattern:      "hit",
		})
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	}
}

// A search over a tree that is being written to answers what did not change. A
// changed file or directory below the selected path is a gap: nothing read from
// it is returned.
func TestSearchNativeChangedEntriesAreSkipped(t *testing.T) {
	// The files are read in this order: a.md, logs/first.md, logs/second.md,
	// z.md.
	tree := func(t *testing.T) (clientport.Descriptor, *Client) {
		d := fixture(t)
		if err := os.Mkdir(filepath.Join(d.Root, "logs"), 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"a.md", "logs/first.md", "logs/second.md", "z.md"} {
			put(t, d, name, []byte("hit"))
		}
		// Passed over in logs/: what a dropped directory takes with it. The names
		// keep the order of the reads that the cases count.
		put(t, d, "logs/zz.bin", []byte{0})
		if err := os.Symlink("first.md", filepath.Join(d.Root, "logs/alias.md")); err != nil {
			t.Fatal(err)
		}
		age(t, d, "logs", ".")
		return d, New(d.Root + "-home")
	}
	for _, test := range []struct {
		name   string
		read   int
		change func(*testing.T, clientport.Descriptor)
		want   string
		// counted is what the answer still says it passed over.
		counted folder.Unshown
	}{
		{"file rewritten", 1, func(t *testing.T, d clientport.Descriptor) { put(t, d, "a.md", []byte("hit, rewritten")) }, "logs/first.md,logs/second.md,z.md", folder.Unshown{
			Links:   1,
			NotText: 1,
		}},
		{"entry removed", 2, func(t *testing.T, d clientport.Descriptor) {
			if err := os.Remove(filepath.Join(d.Root, "logs/second.md")); err != nil {
				t.Fatal(err)
			}
		}, "a.md,z.md", folder.Unshown{}},
		{"entry added", 3, func(t *testing.T, d clientport.Descriptor) { put(t, d, "logs/new.md", []byte("hit")) }, "a.md,z.md", folder.Unshown{}},
		{"directory replaced", 2, func(t *testing.T, d clientport.Descriptor) {
			if err := os.Rename(filepath.Join(d.Root, "logs"), filepath.Join(t.TempDir(), "old")); err != nil {
				t.Skip("the temporary directories are not on one volume")
			}
		}, "", folder.Unshown{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			d, w := tree(t)
			onRead(w, test.read, func() { test.change(t, d) })
			out, err := w.Search(context.Background(), clientport.SearchRequest{
				Workspace:    d,
				RelativePath: ".",
				Pattern:      "hit",
			})
			if test.want == "" {
				// Moving a directory out of the root changes the root itself.
				if out != nil {
					t.Fatal("moved subtree disclosed")
				}
				expectCode(t, err, "WORKSPACE_RACE_DETECTED")
				return
			}
			if err != nil || found(out) != test.want || !out.ScanLimited || out.ResultLimited || out.Unshown != test.counted {
				t.Fatalf("changed entry: %+v %v", out, err)
			}
		})
	}
	t.Run("the selected directory itself", func(t *testing.T) {
		for _, selected := range []string{".", "logs"} {
			d, w := tree(t)
			onRead(w, 1, func() { put(t, d, filepath.Join(selected, "new.md"), []byte("hit")) })
			out, err := w.Search(context.Background(), clientport.SearchRequest{
				Workspace:    d,
				RelativePath: selected,
				Pattern:      "hit",
			})
			if out != nil {
				t.Fatal("changed selection disclosed")
			}
			expectCode(t, err, "WORKSPACE_RACE_DETECTED")
		}
	})
	// Matches that are dropped give their room back: what follows is searched.
	t.Run("a dropped directory had filled the result", func(t *testing.T) {
		d, w := tree(t)
		put(t, d, "logs/first.md", []byte(strings.Repeat("hit\n", searchMatches+20)))
		onRead(w, 2, func() { put(t, d, "logs/new.md", []byte("hit")) })
		out, err := w.Search(context.Background(), clientport.SearchRequest{
			Workspace:    d,
			RelativePath: ".",
			Pattern:      "hit",
		})
		if err != nil || found(out) != "a.md,z.md" || !out.ScanLimited || out.ResultLimited || out.Unshown != (folder.Unshown{}) {
			t.Fatalf("dropped matches: %+v %v", out, err)
		}
	})
}

func TestSearchNativeDenialAliasesAndDirectorySwap(t *testing.T) {
	for _, test := range []struct {
		name string
		deny string
	}{{"Café.md", "Café.md"}, {"STRASSE.md", "Straße.md"}} {
		t.Run(test.name, func(t *testing.T) {
			d := fixture(t)
			put(t, d, test.name, []byte("hit"))
			d.DeniedPaths = []string{test.deny}
			out, err := New(d.Root+"-home").Search(context.Background(), clientport.SearchRequest{
				Workspace:    d,
				RelativePath: ".",
				Pattern:      "hit",
			})
			if err != nil || len(out.Matches) != 0 {
				t.Fatalf("denial alias: %+v %v", out, err)
			}
		})
	}
	d := fixture(t)
	if err := os.Mkdir(filepath.Join(d.Root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	put(t, d, "sub/note.md", []byte("hit"))
	w := New(d.Root + "-home")
	w.afterRead = func() {
		w.afterRead = nil
		if err := os.Rename(filepath.Join(d.Root, "sub"), filepath.Join(d.Root, "old")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(d.Root, "sub"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	out, err := w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: "sub",
		Pattern:      "hit",
	})
	if out != nil {
		t.Fatal("swapped subtree disclosed")
	}
	expectCode(t, err, "WORKSPACE_RACE_DETECTED")
}
