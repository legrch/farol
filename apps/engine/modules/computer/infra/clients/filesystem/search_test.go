package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// TestSearchPure* never opens a workspace, touches native storage or spawns a
// helper. TestSearchNative* uses disposable real filesystem state and MUST be
// selected separately once the exclusive native lane has been released.
func pureSearch(t *testing.T, pattern string) *searchScan {
	t.Helper()
	expression, err := searchExpression(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return &searchScan{
		ctx:        context.Background(),
		deadline:   time.Now().Add(time.Minute),
		expression: expression,
		result:     &clientport.SearchResponse{Matches: []workspace.Match{}},
	}
}
func TestSearchPureSaysThatItStoppedEarly(t *testing.T) {
	late := pureSearch(t, "hit")
	late.deadline = time.Now().Add(-time.Second)
	if err := late.checkpoint(); err != nil || !late.stop || !late.result.Unshown.StoppedEarly || !late.result.ScanLimited {
		t.Fatalf("deadline: %+v %v", late.result, err)
	}
	full := pureSearch(t, "hit")
	full.bytes = searchTotalBytes - 1
	if allowed, err := full.allowBytes(2, searchFileBytes, false); err != nil || allowed || !full.stop || !full.result.Unshown.StoppedEarly || !full.result.ScanLimited {
		t.Fatalf("byte budget: %+v %v", full.result, err)
	}
	// A single file over its own bound stops nothing.
	large := pureSearch(t, "hit")
	if allowed, err := large.allowBytes(searchFileBytes+1, searchFileBytes, false); err != nil || allowed || large.stop || large.result.Unshown.StoppedEarly {
		t.Fatalf("one large file: %+v %v", large.result, err)
	}
}

// found is the paths of the matches, in order.
func found(out *clientport.SearchResponse) string {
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

// A walk that reaches its deadline keeps what it has proven.
func TestSearchNativeDeadlineKeepsProvenMatches(t *testing.T) {
	d := fixture(t)
	if err := os.Mkdir(filepath.Join(d.Root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.md", "sub/b.md", "z.md"} {
		put(t, d, name, []byte("hit"))
	}
	w := New(d.Root + "-home")
	p, err := w.parsePolicy(d)
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := openedRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(root)
	s := pureSearch(t, "hit")
	s.workspace, s.root, s.policy = w, root, p
	onRead(w, 2, func() { s.deadline = time.Now().Add(-time.Second) })
	if err := s.directory(root, nil, nil, 0); err != nil || found(s.result) != "a.md" || !s.result.ScanLimited || s.result.ResultLimited {
		t.Fatalf("deadline: %+v %v", s.result, err)
	}
}

func TestSearchNativeMarkdownListReadSearchParity(t *testing.T) {
	d := fixture(t)
	w := New(d.Root + "-home")
	for _, name := range []string{"README.md", "TODAY.md", "Note with spaces 🌊.md"} {
		put(t, d, name, []byte("# Known Markdown\r\nПривет 🌊\n"))
	}
	if err := os.Mkdir(filepath.Join(d.Root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	put(t, d, "sub/Nested.md", []byte("# Known Markdown"))
	put(t, d, "empty.md", []byte{})
	for generation := 0; generation < 3; generation++ {
		out, err := w.Search(context.Background(), clientport.SearchRequest{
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
		listed, err := w.List(context.Background(), clientport.ListRequest{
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
			read, err := w.Read(context.Background(), clientport.ReadRequest{
				Workspace:    d,
				RelativePath: name,
			})
			if err != nil || !strings.Contains(read.Text, "Markdown") {
				t.Fatalf("read %s: %v", name, err)
			}
		}
	}
	out, err := w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: "sub",
		Pattern:      "Markdown",
	})
	if err != nil || len(out.Matches) != 1 || out.Matches[0].Path != "sub/Nested.md" {
		t.Fatalf("relative scope: %+v %v", out, err)
	}
	out, err = w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: "empty.md",
		Pattern:      "^",
	})
	if err != nil || out.Matches == nil || len(out.Matches) != 0 {
		t.Fatalf("empty file: %+v %v", out, err)
	}
}

func TestSearchNativeFiltersAndExplicitRefusals(t *testing.T) {
	d := fixture(t)
	w := New(d.Root + "-home")
	put(t, d, "visible.md", []byte("hit"))
	put(t, d, "private.md", []byte("hit"))
	put(t, d, ".env", []byte("hit synthetic"))
	put(t, d, ".SSH", []byte("hit synthetic"))
	put(t, d, "binary", []byte{'h', 'i', 't', 0})
	put(t, d, "invalid", []byte{255})
	put(t, d, "hard.md", []byte("hit"))
	put(t, d, "ignored.md", []byte("hit"))
	put(t, d, ".gitignore", []byte("ignored.md\n"))
	if err := os.Link(filepath.Join(d.Root, "hard.md"), filepath.Join(d.Root, "hard2.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("visible.md", filepath.Join(d.Root, "link.md")); err != nil {
		t.Fatal(err)
	}
	d.DeniedPaths = []string{"private.md"}
	out, err := w.Search(context.Background(), clientport.SearchRequest{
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
		out, err := w.Search(context.Background(), clientport.SearchRequest{
			Workspace:    d,
			RelativePath: test.path,
			Pattern:      "hit",
		})
		if out != nil {
			t.Fatalf("disclosed %s", test.path)
		}
		expectCode(t, err, test.code)
	}
	out, err = w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: "ignored.md",
		Pattern:      "hit",
	})
	if err != nil || len(out.Matches) != 1 {
		t.Fatal("explicit file failed to override ignore")
	}
	d.ExactFilePaths = []string{"visible.md"}
	out, err = w.Search(context.Background(), clientport.SearchRequest{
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
	put(t, d, "folder/note.md", []byte("hit"))
	d.ExactFilePaths = append(d.ExactFilePaths, "folder")
	for _, path := range []string{".", "folder", "folder/note.md", "ignored.md"} {
		out, err = w.Search(context.Background(), clientport.SearchRequest{
			Workspace:    d,
			RelativePath: path,
			Pattern:      "hit",
		})
		if out != nil {
			t.Fatalf("disclosed %s beside the exact files", path)
		}
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	}
}
func TestSearchNativeBoundsAndNestedIgnore(t *testing.T) {
	d := fixture(t)
	w := New(d.Root + "-home")
	put(t, d, "hits.md", []byte(strings.Repeat("hit\n", 101)))
	out, err := w.Search(context.Background(), clientport.SearchRequest{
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
	_, err = w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: "oversized",
		Pattern:      "hit",
	})
	expectCode(t, err, "WORKSPACE_FILE_TOO_LARGE")
	out, err = w.Search(context.Background(), clientport.SearchRequest{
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
	put(t, d, ".gitignore", []byte("*.md\n!hits.md\n"))
	put(t, d, "sub/.gitignore", []byte("!keep.md\n"))
	put(t, d, "sub/keep.md", []byte("hit"))
	put(t, d, "sub/skip.md", []byte("hit"))
	out, err = w.Search(context.Background(), clientport.SearchRequest{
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
			d := fixture(t)
			put(t, d, "note.md", []byte("hit"))
			initial := time.Unix(946684800, 0)
			if err := os.Chtimes(filepath.Join(d.Root, "note.md"), initial, initial); err != nil {
				t.Fatal(err)
			}
			w := New(d.Root + "-home")
			w.afterRead = func() {
				w.afterRead = nil
				switch kind {
				case "same-size":
					put(t, d, "note.md", []byte("new"))
				case "growth":
					put(t, d, "note.md", []byte("hit-more"))
				case "replace":
					if err := os.Rename(filepath.Join(d.Root, "note.md"), filepath.Join(d.Root, "old.md")); err != nil {
						t.Fatal(err)
					}
					put(t, d, "note.md", []byte("hit"))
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
			out, err := w.Search(context.Background(), clientport.SearchRequest{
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
			expectCode(t, err, code)
		})
	}
	d := fixture(t)
	put(t, d, "note.md", []byte("hit"))
	// A stale saved pair (a reboot renumbered the volume) no longer refuses.
	d.ApprovedRoot.Device, d.ApprovedRoot.Inode = "1", "1"
	_, err := New(d.Root+"-home").Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: "note.md",
		Pattern:      "hit",
	})
	if err != nil {
		t.Fatalf("stale saved identity refused: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = New(d.Root+"-home").Search(ctx, clientport.SearchRequest{
		Workspace:    d,
		RelativePath: "note.md",
		Pattern:      "hit",
	})
	expectCode(t, err, "WORKSPACE_REQUEST_CANCELLED")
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
				d := fixture(t)
				for _, name := range []string{"app", "app/sub"} {
					if err := os.Mkdir(filepath.Join(d.Root, name), 0700); err != nil {
						t.Fatal(err)
					}
				}
				put(t, d, place.ignore, []byte("secret.md\n"))
				put(t, d, place.secret, []byte("hit ignored"))
				put(t, d, "app/visible.md", []byte("hit"))
				age(t, d, place.ignore, "app/sub", "app", ".")
				w := New(d.Root + "-home")
				onRead(w, 1, func() {
					if err := change(filepath.Join(d.Root, place.ignore)); err != nil {
						t.Fatal(err)
					}
				})
				out, err := w.Search(context.Background(), clientport.SearchRequest{
					Workspace:    d,
					RelativePath: "app",
					Pattern:      "hit",
				})
				if place.refused {
					if out != nil {
						t.Fatalf("searched without its rules: %s %+v", found(out), out)
					}
					expectCode(t, err, "WORKSPACE_RACE_DETECTED")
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
	d := fixture(t)
	put(t, d, ".gitignore", []byte("secret.md\n"))
	put(t, d, "secret.md", []byte("hit ignored"))
	put(t, d, "visible.md", []byte("hit"))
	age(t, d, ".gitignore", ".")
	w := New(d.Root + "-home")
	onRead(w, 2, func() {
		if err := os.WriteFile(filepath.Join(d.Root, ".gitignore"), []byte("secret.md\nhit\n"), 0600); err != nil {
			t.Fatal(err)
		}
	})
	out, err := w.Search(context.Background(), clientport.SearchRequest{
		Workspace:    d,
		RelativePath: ".",
		Pattern:      "hit",
	})
	if err != nil || found(out) != "visible.md" || !out.ScanLimited {
		t.Fatalf("searched without its rules: %+v %v", out, err)
	}
}
