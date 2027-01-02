package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/scan"
	"github.com/legrch/farol/tests/support/rootfixture"
)

// The bounds of a search that these tests fill; the search owns them.
const (
	searchFileBytes = 8 * 1024 * 1024
	searchMatches   = 100
)

// found is the paths of the matches, in order.
func found(out *clientport.SearchResult) string {
	var paths []string
	for _, match := range out.Matches {
		paths = append(paths, match.Path)
	}
	return strings.Join(paths, ",")
}

// age dates the files and directories of names long ago, so that a change made
// during a search shows however coarse the filesystem's clock is.
func age(t *testing.T, d clientport.Descriptor, names ...string) {
	t.Helper()
	long := time.Unix(946684800, 0)
	for _, name := range names {
		if err := os.Chtimes(filepath.Join(d.Root, name), long, long); err != nil {
			t.Fatal(err)
		}
	}
}

// onRead runs change once, while the search reads its n-th file.
func onRead(w *Client, n int, change func()) {
	reads := 0
	w.afterRead = func() {
		if reads++; reads == n {
			change()
		}
	}
}

func TestSearchNativeMarkdownListReadSearchParity(t *testing.T) {
	d := rootfixture.Descriptor(t)
	w := New(d.Root + "-home")
	for _, name := range []string{"README.md", "TODAY.md", "Note with spaces 🌊.md"} {
		rootfixture.Put(t, d, name, []byte("# Known Markdown\r\nПривет 🌊\n"))
	}
	if err := os.Mkdir(filepath.Join(d.Root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, "sub/Nested.md", []byte("# Known Markdown"))
	rootfixture.Put(t, d, "empty.md", []byte{})
	for generation := 0; generation < 3; generation++ {
		out, err := w.Search(context.Background(), clientport.SearchParams{
			Workspace:    d,
			RelativePath: ".",
			Pattern:      "Markdown",
		})
		if err != nil {
			t.Fatal(err)
		}
		if out.ResultLimited || out.ScanLimited || len(out.Matches) != 4 || out.Binding.ApprovedRoot != d.ApprovedRoot || out.Binding.Root != d.Root {
			t.Fatalf("lost Markdown generation %d: %+v", generation, out)
		}
		listed, err := w.List(context.Background(), clientport.ListParams{
			Workspace:    d,
			RelativePath: ".",
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"README.md", "TODAY.md", "Note with spaces 🌊.md"} {
			found := false
			for _, entry := range listed.Entries {
				if entry == name {
					found = true
				}
			}
			if !found {
				t.Fatalf("known Markdown absent from list: %s", name)
			}
			read, err := w.Read(context.Background(), clientport.ReadParams{
				Workspace:    d,
				RelativePath: name,
			})
			if err != nil || !strings.Contains(read.Text, "Markdown") {
				t.Fatalf("read %s: %v", name, err)
			}
		}
	}
	out, err := w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "sub",
		Pattern:      "Markdown",
	})
	if err != nil || len(out.Matches) != 1 || out.Matches[0].Path != "sub/Nested.md" {
		t.Fatalf("relative scope: %+v %v", out, err)
	}
	out, err = w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "empty.md",
		Pattern:      "^",
	})
	if err != nil || out.Matches == nil || len(out.Matches) != 0 {
		t.Fatalf("empty file: %+v %v", out, err)
	}
}

func TestSearchNativeFiltersAndExplicitRefusals(t *testing.T) {
	d := rootfixture.Descriptor(t)
	w := New(d.Root + "-home")
	rootfixture.Put(t, d, "visible.md", []byte("hit"))
	rootfixture.Put(t, d, "private.md", []byte("hit"))
	rootfixture.Put(t, d, ".env", []byte("hit synthetic"))
	rootfixture.Put(t, d, ".SSH", []byte("hit synthetic"))
	rootfixture.Put(t, d, "binary", []byte{'h', 'i', 't', 0})
	rootfixture.Put(t, d, "invalid", []byte{255})
	rootfixture.Put(t, d, "hard.md", []byte("hit"))
	rootfixture.Put(t, d, "ignored.md", []byte("hit"))
	rootfixture.Put(t, d, ".gitignore", []byte("ignored.md\n"))
	if err := os.Link(filepath.Join(d.Root, "hard.md"), filepath.Join(d.Root, "hard2.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("visible.md", filepath.Join(d.Root, "link.md")); err != nil {
		t.Fatal(err)
	}
	d.DeniedPaths = []string{"private.md"}
	out, err := w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "hit",
	})
	if err != nil || len(out.Matches) != 1 || out.Matches[0].Path != "visible.md" {
		t.Fatalf("filtered search: %+v %v", out, err)
	}
	for _, test := range []struct {
		path string
		code string
	}{{"private.md", "WORKSPACE_PATH_REFUSED"}, {".env", "WORKSPACE_PATH_REFUSED"}, {".SSH", "WORKSPACE_PATH_REFUSED"}, {"link.md", "WORKSPACE_PATH_REFUSED"}, {"hard.md", "WORKSPACE_PATH_REFUSED"}, {"binary", "WORKSPACE_NOT_TEXT"}, {"invalid", "WORKSPACE_NOT_TEXT"}, {"absent", "WORKSPACE_NOT_FOUND"}} {
		out, err := w.Search(context.Background(), clientport.SearchParams{
			Workspace:    d,
			RelativePath: test.path,
			Pattern:      "hit",
		})
		if out != nil {
			t.Fatalf("disclosed %s", test.path)
		}
		rootfixture.Code(t, err, test.code)
	}
	out, err = w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "ignored.md",
		Pattern:      "hit",
	})
	if err != nil || len(out.Matches) != 1 {
		t.Fatal("explicit file failed to override ignore")
	}
	d.ExactFilePaths = []string{"visible.md"}
	out, err = w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "visible.md",
		Pattern:      "hit",
	})
	if err != nil || len(out.Matches) != 1 {
		t.Fatal("exact file failed")
	}
	// Exact files are files: no folder becomes one by being named.
	if err := os.Mkdir(filepath.Join(d.Root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, "folder/note.md", []byte("hit"))
	d.ExactFilePaths = append(d.ExactFilePaths, "folder")
	for _, path := range []string{".", "folder", "folder/note.md", "ignored.md"} {
		out, err = w.Search(context.Background(), clientport.SearchParams{
			Workspace:    d,
			RelativePath: path,
			Pattern:      "hit",
		})
		if out != nil {
			t.Fatalf("disclosed %s beside the exact files", path)
		}
		rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	}
}

func TestSearchNativeBoundsAndNestedIgnore(t *testing.T) {
	d := rootfixture.Descriptor(t)
	w := New(d.Root + "-home")
	rootfixture.Put(t, d, "hits.md", []byte(strings.Repeat("hit\n", 101)))
	out, err := w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "hits.md",
		Pattern:      "hit",
	})
	if err != nil || len(out.Matches) != 100 || !out.ResultLimited || out.ScanLimited {
		t.Fatalf("result bound: %+v %v", out, err)
	}
	file, err := os.Create(filepath.Join(d.Root, "oversized"))
	if err != nil {
		t.Fatal(err)
	}
	err = file.Truncate(searchFileBytes + 1)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "oversized",
		Pattern:      "hit",
	})
	rootfixture.Code(t, err, "WORKSPACE_FILE_TOO_LARGE")
	out, err = w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "absent",
	})
	if err != nil || !out.ScanLimited || out.ResultLimited || len(out.Matches) != 0 {
		t.Fatalf("scan bound: %+v %v", out, err)
	}
	if err := os.Mkdir(filepath.Join(d.Root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, ".gitignore", []byte("*.md\n!hits.md\n"))
	rootfixture.Put(t, d, "sub/.gitignore", []byte("!keep.md\n"))
	rootfixture.Put(t, d, "sub/keep.md", []byte("hit"))
	rootfixture.Put(t, d, "sub/skip.md", []byte("hit"))
	out, err = w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "sub",
		Pattern:      "hit",
	})
	if err != nil || len(out.Matches) != 1 || out.Matches[0].Path != "sub/keep.md" {
		t.Fatalf("nested rules: %+v %v", out, err)
	}
}

func TestSearchNativeRaceRootAndCancellation(t *testing.T) {
	for _, kind := range []string{"same-size", "growth", "replace", "root"} {
		t.Run(kind, func(t *testing.T) {
			d := rootfixture.Descriptor(t)
			rootfixture.Put(t, d, "note.md", []byte("hit"))
			initial := time.Unix(946684800, 0)
			if err := os.Chtimes(filepath.Join(d.Root, "note.md"), initial, initial); err != nil {
				t.Fatal(err)
			}
			w := New(d.Root + "-home")
			w.afterRead = func() {
				w.afterRead = nil
				switch kind {
				case "same-size":
					rootfixture.Put(t, d, "note.md", []byte("new"))
				case "growth":
					rootfixture.Put(t, d, "note.md", []byte("hit-more"))
				case "replace":
					if err := os.Rename(filepath.Join(d.Root, "note.md"), filepath.Join(d.Root, "old.md")); err != nil {
						t.Fatal(err)
					}
					rootfixture.Put(t, d, "note.md", []byte("hit"))
				case "root":
					if err := os.Rename(d.Root, d.Root+"-old"); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { os.RemoveAll(d.Root + "-old") })
					if err := os.Mkdir(d.Root, 0700); err != nil {
						t.Fatal(err)
					}
				}
			}
			out, err := w.Search(context.Background(), clientport.SearchParams{
				Workspace:    d,
				RelativePath: "note.md",
				Pattern:      "hit",
			})
			if out != nil {
				t.Fatal("raced bytes disclosed")
			}
			code := "WORKSPACE_RACE_DETECTED"
			if kind == "root" {
				code = "WORKSPACE_ROOT_CHANGED"
			}
			rootfixture.Code(t, err, code)
		})
	}
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "note.md", []byte("hit"))
	// A stale saved pair (a reboot renumbered the volume) no longer refuses.
	d.ApprovedRoot.Device, d.ApprovedRoot.Inode = "1", "1"
	_, err := New(d.Root+"-home").Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "note.md",
		Pattern:      "hit",
	})
	if err != nil {
		t.Fatalf("stale saved identity refused: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = New(d.Root+"-home").Search(ctx, clientport.SearchParams{
		Workspace:    d,
		RelativePath: "note.md",
		Pattern:      "hit",
	})
	rootfixture.Code(t, err, "WORKSPACE_REQUEST_CANCELLED")
}

// A .gitignore that changes or goes away while it is read never means "no
// rules": what it may cover is not searched.
func TestSearchNativeChangedIgnoreKeepsItsFilesOut(t *testing.T) {
	changes := map[string]func(string) error{
		"rewritten": func(path string) error { return os.WriteFile(path, []byte("secret.md\nother\n"), 0600) },
		"removed":   os.Remove,
	}
	for _, place := range []struct {
		name   string
		ignore string
		secret string
		// refused: the ignore file rules what the request names.
		refused bool
	}{
		{"child", "app/sub/.gitignore", "app/sub/secret.md", false},
		{"selected", "app/.gitignore", "app/secret.md", true},
		{"ancestor", ".gitignore", "app/secret.md", true},
	} {
		for how, change := range changes {
			t.Run(place.name+" "+how, func(t *testing.T) {
				d := rootfixture.Descriptor(t)
				for _, name := range []string{"app", "app/sub"} {
					if err := os.Mkdir(filepath.Join(d.Root, name), 0700); err != nil {
						t.Fatal(err)
					}
				}
				rootfixture.Put(t, d, place.ignore, []byte("secret.md\n"))
				rootfixture.Put(t, d, place.secret, []byte("hit ignored"))
				rootfixture.Put(t, d, "app/visible.md", []byte("hit"))
				age(t, d, place.ignore, "app/sub", "app", ".")
				w := New(d.Root + "-home")
				onRead(w, 1, func() {
					if err := change(filepath.Join(d.Root, place.ignore)); err != nil {
						t.Fatal(err)
					}
				})
				out, err := w.Search(context.Background(), clientport.SearchParams{
					Workspace:    d,
					RelativePath: "app",
					Pattern:      "hit",
				})
				if place.refused {
					if out != nil {
						t.Fatalf("searched without its rules: %s %+v", found(out), out)
					}
					rootfixture.Code(t, err, "WORKSPACE_RACE_DETECTED")
					return
				}
				if err != nil || found(out) != "app/visible.md" || !out.ScanLimited {
					t.Fatalf("searched without its rules: %+v %v", out, err)
				}
			})
		}
	}
}

// The walk reads an ignore file a second time, as a file like any other. A
// change then leaves the rules already read in force and the file itself out.
func TestSearchNativeIgnoreChangedAsContentKeepsItsRules(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, ".gitignore", []byte("secret.md\n"))
	rootfixture.Put(t, d, "secret.md", []byte("hit ignored"))
	rootfixture.Put(t, d, "visible.md", []byte("hit"))
	age(t, d, ".gitignore", ".")
	w := New(d.Root + "-home")
	onRead(w, 2, func() {
		if err := os.WriteFile(filepath.Join(d.Root, ".gitignore"), []byte("secret.md\nhit\n"), 0600); err != nil {
			t.Fatal(err)
		}
	})
	out, err := w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "hit",
	})
	if err != nil || found(out) != "visible.md" || !out.ScanLimited {
		t.Fatalf("searched without its rules: %+v %v", out, err)
	}
}

func TestSearchNativeCountsWhatItPassesOver(t *testing.T) {
	// The policy that walks .git, so that what is passed over there is met.
	d := rootfixture.Descriptor(t)
	d.FilePolicy = authority.RootScopedFiles
	w, err := NewWithFilePolicy(d.Root+"-home", authority.RootScopedFiles)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(d.Root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, "kept.md", []byte("hit"))
	rootfixture.Put(t, d, "image.bin", []byte{0, 1, 2})
	rootfixture.Put(t, d, "latin.txt", []byte{'h', 0xff})
	rootfixture.Put(t, d, "large.log", nil)
	rootfixture.Put(t, d, "twice.md", []byte("hit"))
	rootfixture.Put(t, d, "private.bin", []byte{0})
	rootfixture.Put(t, d, "skipped.bin", []byte{0})
	rootfixture.Put(t, d, ".gitignore", []byte("skipped.bin\nignored-link\n*.tmp\n"))
	// Two names Farol does not take; .gitignore excludes one of them.
	rootfixture.Put(t, d, "odd\x01.md", []byte("hit"))
	rootfixture.Put(t, d, "odd\x01.tmp", []byte("hit"))
	// Git's own objects are not text and are nobody's missing files.
	rootfixture.Put(t, d, ".git/object", []byte{0, 1})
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
	out, err := w.Search(context.Background(), clientport.SearchParams{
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
	d := rootfixture.Descriptor(t)
	w := New(d.Root + "-home")
	for _, name := range []string{"closed", "listed", "open", "ignoring"} {
		if err := os.Mkdir(filepath.Join(d.Root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	rootfixture.Put(t, d, "closed/inside.md", []byte("hit"))
	rootfixture.Put(t, d, "listed/inside.md", []byte("hit"))
	rootfixture.Put(t, d, "ignoring/.gitignore", []byte("unrelated\n"))
	rootfixture.Put(t, d, "ignoring/kept.md", []byte("hit"))
	rootfixture.Put(t, d, "locked.md", []byte("hit"))
	rootfixture.Put(t, d, "open/visible.md", []byte("hit"))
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
	out, err := w.Search(context.Background(), clientport.SearchParams{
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
		_, err := w.Search(context.Background(), clientport.SearchParams{
			Workspace:    d,
			RelativePath: name,
			Pattern:      "hit",
		})
		rootfixture.Code(t, err, "WORKSPACE_PATH_REFUSED")
	}
}

// A search over a tree that is being written to answers what did not change. A
// changed file or directory below the selected path is a gap: nothing read from
// it is returned.
func TestSearchNativeChangedEntriesAreSkipped(t *testing.T) {
	// The files are read in this order: a.md, logs/first.md, logs/second.md,
	// z.md.
	tree := func(t *testing.T) (clientport.Descriptor, *Client) {
		d := rootfixture.Descriptor(t)
		if err := os.Mkdir(filepath.Join(d.Root, "logs"), 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"a.md", "logs/first.md", "logs/second.md", "z.md"} {
			rootfixture.Put(t, d, name, []byte("hit"))
		}
		// Passed over in logs/: what a dropped directory takes with it. The names
		// keep the order of the reads that the cases count.
		rootfixture.Put(t, d, "logs/zz.bin", []byte{0})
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
		{"file rewritten", 1, func(t *testing.T, d clientport.Descriptor) { rootfixture.Put(t, d, "a.md", []byte("hit, rewritten")) }, "logs/first.md,logs/second.md,z.md", folder.Unshown{
			Links:   1,
			NotText: 1,
		}},
		{"entry removed", 2, func(t *testing.T, d clientport.Descriptor) {
			if err := os.Remove(filepath.Join(d.Root, "logs/second.md")); err != nil {
				t.Fatal(err)
			}
		}, "a.md,z.md", folder.Unshown{}},
		{"entry added", 3, func(t *testing.T, d clientport.Descriptor) { rootfixture.Put(t, d, "logs/new.md", []byte("hit")) }, "a.md,z.md", folder.Unshown{}},
		{"directory replaced", 2, func(t *testing.T, d clientport.Descriptor) {
			if err := os.Rename(filepath.Join(d.Root, "logs"), filepath.Join(t.TempDir(), "old")); err != nil {
				t.Skip("the temporary directories are not on one volume")
			}
		}, "", folder.Unshown{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			d, w := tree(t)
			onRead(w, test.read, func() { test.change(t, d) })
			out, err := w.Search(context.Background(), clientport.SearchParams{
				Workspace:    d,
				RelativePath: ".",
				Pattern:      "hit",
			})
			if test.want == "" {
				// Moving a directory out of the root changes the root itself.
				if out != nil {
					t.Fatal("moved subtree disclosed")
				}
				rootfixture.Code(t, err, "WORKSPACE_RACE_DETECTED")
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
			onRead(w, 1, func() { rootfixture.Put(t, d, filepath.Join(selected, "new.md"), []byte("hit")) })
			out, err := w.Search(context.Background(), clientport.SearchParams{
				Workspace:    d,
				RelativePath: selected,
				Pattern:      "hit",
			})
			if out != nil {
				t.Fatal("changed selection disclosed")
			}
			rootfixture.Code(t, err, "WORKSPACE_RACE_DETECTED")
		}
	})
	// Matches that are dropped give their room back: what follows is searched.
	t.Run("a dropped directory had filled the result", func(t *testing.T) {
		d, w := tree(t)
		rootfixture.Put(t, d, "logs/first.md", []byte(strings.Repeat("hit\n", searchMatches+20)))
		onRead(w, 2, func() { rootfixture.Put(t, d, "logs/new.md", []byte("hit")) })
		out, err := w.Search(context.Background(), clientport.SearchParams{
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
			d := rootfixture.Descriptor(t)
			rootfixture.Put(t, d, test.name, []byte("hit"))
			d.DeniedPaths = []string{test.deny}
			out, err := New(d.Root+"-home").Search(context.Background(), clientport.SearchParams{
				Workspace:    d,
				RelativePath: ".",
				Pattern:      "hit",
			})
			if err != nil || len(out.Matches) != 0 {
				t.Fatalf("denial alias: %+v %v", out, err)
			}
		})
	}
	d := rootfixture.Descriptor(t)
	if err := os.Mkdir(filepath.Join(d.Root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Put(t, d, "sub/note.md", []byte("hit"))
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
	out, err := w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "sub",
		Pattern:      "hit",
	})
	if out != nil {
		t.Fatal("swapped subtree disclosed")
	}
	rootfixture.Code(t, err, "WORKSPACE_RACE_DETECTED")
}

// The engine's places are counted in files: a search holds the one it reads
// once, however long its lines are, and copies only what it reports.
func TestSearchNativeHoldsAFileOnce(t *testing.T) {
	d := rootfixture.Descriptor(t)
	w := New(d.Root + "-home")
	rootfixture.Put(t, d, "long.md", []byte(strings.Repeat("a", searchFileBytes-4)+"hit\n"))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out, err := w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "long.md",
		Pattern:      "hit",
	})
	runtime.ReadMemStats(&after)
	if err != nil || len(out.Matches) != 1 || !out.Matches[0].Truncated {
		t.Fatalf("search: %+v %v", out, err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > searchFileBytes*5/4 {
		t.Fatalf("a search of a %d byte file allocated %d", searchFileBytes, allocated)
	}
}

// A file with a second name is left out, and the result says so.
func TestSearchNativeHardLinkedFileIsAGap(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "hard.md", []byte("hit"))
	if err := os.Link(filepath.Join(d.Root, "hard.md"), filepath.Join(d.Root, "hard2.md")); err != nil {
		t.Fatal(err)
	}
	out, err := New(d.Root+"-home").Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "hit",
	})
	if err != nil || len(out.Matches) != 0 || !out.ScanLimited {
		t.Fatalf("a file left out reads as absent: %+v %v", out, err)
	}
}

// A file that is one long line is searched no longer than any other, and gives
// its place up.
func TestSearchNativeStopsInsideALongLine(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "one.json", []byte(strings.Repeat("a", searchFileBytes)))
	gate := scan.NewGate(1, 300*time.Millisecond, 100*time.Millisecond)
	w := New(d.Root + "-home")
	w.searches = gate
	began := time.Now()
	out, err := w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "one.json",
		Pattern:      "a.{0,1000}z",
	})
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the search of one line took %s", took)
	}
	if err != nil || len(out.Matches) != 0 || !out.ScanLimited {
		t.Fatal("a cut search claimed to be whole:", out, err)
	}
	if _, _, err := gate.Enter(context.Background()); err != nil {
		t.Fatal("a cut search kept its place:", err)
	}
}

// The wait is part of the lease: what is left of it is all the search has.
func TestSearchNativeThatWaitedEndsWithItsLease(t *testing.T) {
	d := rootfixture.Descriptor(t)
	rootfixture.Put(t, d, "slow.txt", []byte(strings.Repeat(strings.Repeat("a", 1000)+"\n", 4000)))
	gate := scan.NewGate(1, 1500*time.Millisecond, 200*time.Millisecond)
	w := New(d.Root + "-home")
	w.searches = gate
	leave, _, err := gate.Enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(time.Second, leave)
	began := time.Now()
	out, err := w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: "slow.txt",
		Pattern:      "a.{0,1000}z",
	})
	if took := time.Since(began); took < time.Second || took > 3*time.Second {
		t.Errorf("a search that waited a second of a lease of one and a half ended after %s", took)
	}
	if err != nil || !out.ScanLimited {
		t.Fatal("a search cut by its lease claimed to be whole:", out, err)
	}
}

// The store of a repository sorts first by name. It is searched last, so that
// it cannot fill the result before the sources are read.
func TestSearchNativeGitIsSearchedLast(t *testing.T) {
	d := rootfixture.Descriptor(t)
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
		rootfixture.Put(t, d, name, []byte("hit"))
	}
	search := func(selected, want string, limited, scanned bool) {
		t.Helper()
		out, err := w.Search(context.Background(), clientport.SearchParams{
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
	onRead(w, 3, func() { rootfixture.Put(t, d, ".git/index.lock", []byte("x")) })
	search(".", "repo/src.md,z.md,repo/.GIT/notes", false, true)
	w.afterRead = nil
	rootfixture.Put(t, d, ".git/notes", []byte(strings.Repeat("hit\n", searchMatches+20)))
	out, err := w.Search(context.Background(), clientport.SearchParams{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "hit",
	})
	if err != nil || len(out.Matches) != searchMatches || !out.ResultLimited || out.Matches[0].Path != "repo/src.md" || out.Matches[1].Path != "z.md" {
		t.Fatalf("a repository's store filled the result: %+v %v", out, err)
	}
}

// A search that cannot run is refused before it would take a place.
func TestARefusedSearchTakesNoPlace(t *testing.T) {
	gate := scan.NewGate(0, time.Hour, 0)
	workspace := &Client{
		homeDirectory: t.TempDir(),
		searches:      gate,
	}
	_, err := workspace.Search(context.Background(), clientport.SearchParams{Pattern: "(?<name>a)"})
	rootfixture.Code(t, err, "WORKSPACE_INVALID_REQUEST")
}
