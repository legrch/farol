package filesystem

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	folderdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"golang.org/x/sys/unix"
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
	return &searchScan{ctx: context.Background(), deadline: time.Now().Add(time.Minute), expression: expression, result: &store.SearchResponse{Matches: []store.SearchMatch{}}}
}
func TestSearchPureLinesUTF8AndExcerpt(t *testing.T) {
	s := pureSearch(t, "hit")
	text := "first\r\nhit\v🌊\u2028same\r\n" + strings.Repeat("🌊", 700) + "hit" + strings.Repeat("Ж", 50) + "\n"
	if err := s.lines("Note with spaces 🌊.md", []byte(text)); err != nil {
		t.Fatal(err)
	}
	if len(s.result.Matches) != 2 || s.result.Matches[0].Line != 2 || s.result.Matches[0].Text != "hit�🌊\u2028same" || s.result.Matches[0].Truncated || s.result.Matches[1].Line != 3 || !s.result.Matches[1].Truncated || len([]rune(s.result.Matches[1].Text)) != 500 || !strings.Contains(s.result.Matches[1].Text, "hit") {
		t.Fatalf("line/excerpt %+v", s.result)
	}
	s = pureSearch(t, "^")
	if err := s.lines("empty.md", nil); err != nil || len(s.result.Matches) != 0 {
		t.Fatal("empty input had a line")
	}
	if err := s.lines("lines.md", []byte("\n\n")); err != nil || len(s.result.Matches) != 2 {
		t.Fatal("phantom final LF hit or lost empty lines")
	}
	s = pureSearch(t, "hit")
	s.lines("long.md", []byte(strings.Repeat("a", 600)+"hit"+strings.Repeat("b", 100)))
	if !strings.Contains(s.result.Matches[0].Text, "hit") {
		t.Fatal("long line hid match")
	}
}
func TestSearchPureLimitsAreIndependent(t *testing.T) {
	for _, n := range []int{100, 101} {
		s := pureSearch(t, "hit")
		s.lines("note.md", []byte(strings.Repeat("hit\n", n)))
		if len(s.result.Matches) != 100 || s.result.ResultLimited != (n > 100) || s.result.ScanLimited {
			t.Fatalf("result limit n=%d %+v", n, s.result)
		}
	}
	s := pureSearch(t, "hit")
	s.output = searchOutputBytes - 1
	s.lines("note.md", []byte("hit"))
	if !s.result.ResultLimited || s.result.ScanLimited || len(s.result.Matches) != 0 {
		t.Fatal("lost serialized-byte ceiling")
	}
	s = pureSearch(t, "hit")
	s.lines("first.md", []byte("hit"))
	s.deadline = time.Now().Add(-time.Second)
	if err := s.lines("note.md", []byte("hit")); err != nil || len(s.result.Matches) != 1 || !s.result.ScanLimited || s.result.ResultLimited || !s.stop {
		t.Fatalf("deadline lost what was found or became absence: %+v %v", s.result, err)
	}
	s = pureSearch(t, "hit")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.ctx = ctx
	expectCode(t, s.lines("note.md", []byte("hit")), "WORKSPACE_REQUEST_CANCELLED")
}

type searchPureNames struct{ names []string }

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
	out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "hit"})
	if err != nil {
		t.Fatal(err)
	}
	want := folderdomain.Unshown{Links: 1, HardLinks: 2, Special: 1, Unnamed: 1, TooLarge: 1, NotText: 2}
	if len(out.Matches) != 1 || !out.ScanLimited || out.Unshown != want {
		t.Fatalf("passed over: %d matches, %+v", len(out.Matches), out.Unshown)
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
	for name, mode := range map[string][2]os.FileMode{"closed": {0, 0700}, "listed": {0444, 0700}, "ignoring/.gitignore": {0, 0600}, "locked.md": {0, 0600}} {
		path := filepath.Join(d.Root, name)
		if err := os.Chmod(path, mode[0]); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, mode[1]) })
	}
	out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "hit"})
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
		_, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: name, Pattern: "hit"})
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	}
}

// found is the paths of the matches, in order.
func found(out *store.SearchResponse) string {
	var paths []string
	for _, match := range out.Matches {
		paths = append(paths, match.Path)
	}
	return strings.Join(paths, ",")
}

// age dates the files and directories of names long ago, so that a change made
// during a search shows however coarse the filesystem's clock is.
func age(t *testing.T, d store.Descriptor, names ...string) {
	t.Helper()
	long := time.Unix(946684800, 0)
	for _, name := range names {
		if err := os.Chtimes(filepath.Join(d.Root, name), long, long); err != nil {
			t.Fatal(err)
		}
	}
}

// onRead runs change once, while the search reads its n-th file.
func onRead(w *Workspace, n int, change func()) {
	reads := 0
	w.afterRead = func() {
		if reads++; reads == n {
			change()
		}
	}
}

// A search over a tree that is being written to answers what did not change. A
// changed file or directory below the selected path is a gap: nothing read from
// it is returned.
func TestSearchNativeChangedEntriesAreSkipped(t *testing.T) {
	// The files are read in this order: a.md, logs/first.md, logs/second.md,
	// z.md.
	tree := func(t *testing.T) (store.Descriptor, *Workspace) {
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
		change func(*testing.T, store.Descriptor)
		want   string
		// counted is what the answer still says it passed over.
		counted folderdomain.Unshown
	}{
		{"file rewritten", 1, func(t *testing.T, d store.Descriptor) { put(t, d, "a.md", []byte("hit, rewritten")) }, "logs/first.md,logs/second.md,z.md", folderdomain.Unshown{Links: 1, NotText: 1}},
		{"entry removed", 2, func(t *testing.T, d store.Descriptor) {
			if err := os.Remove(filepath.Join(d.Root, "logs/second.md")); err != nil {
				t.Fatal(err)
			}
		}, "a.md,z.md", folderdomain.Unshown{}},
		{"entry added", 3, func(t *testing.T, d store.Descriptor) { put(t, d, "logs/new.md", []byte("hit")) }, "a.md,z.md", folderdomain.Unshown{}},
		{"directory replaced", 2, func(t *testing.T, d store.Descriptor) {
			if err := os.Rename(filepath.Join(d.Root, "logs"), filepath.Join(t.TempDir(), "old")); err != nil {
				t.Skip("the temporary directories are not on one volume")
			}
		}, "", folderdomain.Unshown{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			d, w := tree(t)
			onRead(w, test.read, func() { test.change(t, d) })
			out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "hit"})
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
			out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: selected, Pattern: "hit"})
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
		out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "hit"})
		if err != nil || found(out) != "a.md,z.md" || !out.ScanLimited || out.ResultLimited || out.Unshown != (folderdomain.Unshown{}) {
			t.Fatalf("dropped matches: %+v %v", out, err)
		}
	})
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
		out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: selected, Pattern: "hit"})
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
	out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "hit"})
	if err != nil || len(out.Matches) != searchMatches || !out.ResultLimited || out.Matches[0].Path != "repo/src.md" || out.Matches[1].Path != "z.md" {
		t.Fatalf("a repository's store filled the result: %+v %v", out, err)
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
		out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "Markdown"})
		if err != nil {
			t.Fatal(err)
		}
		if out.ResultLimited || out.ScanLimited || len(out.Matches) != 4 || out.Binding.ApprovedRoot != d.ApprovedRoot || out.Binding.Root != d.Root {
			t.Fatalf("lost Markdown generation %d: %+v", generation, out)
		}
		listed, err := w.List(context.Background(), store.ListRequest{Workspace: d, RelativePath: "."})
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
			read, err := w.Read(context.Background(), store.ReadRequest{Workspace: d, RelativePath: name})
			if err != nil || !strings.Contains(read.Text, "Markdown") {
				t.Fatalf("read %s: %v", name, err)
			}
		}
	}
	out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "sub", Pattern: "Markdown"})
	if err != nil || len(out.Matches) != 1 || out.Matches[0].Path != "sub/Nested.md" {
		t.Fatalf("relative scope: %+v %v", out, err)
	}
	out, err = w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "empty.md", Pattern: "^"})
	if err != nil || out.Matches == nil || len(out.Matches) != 0 {
		t.Fatalf("empty file: %+v %v", out, err)
	}
}

// The engine's places are counted in files: a search holds the one it reads
// once, however long its lines are, and copies only what it reports.
func TestSearchNativeHoldsAFileOnce(t *testing.T) {
	d := fixture(t)
	w := New(d.Root + "-home")
	put(t, d, "long.md", []byte(strings.Repeat("a", searchFileBytes-4)+"hit\n"))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "long.md", Pattern: "hit"})
	runtime.ReadMemStats(&after)
	if err != nil || len(out.Matches) != 1 || !out.Matches[0].Truncated {
		t.Fatalf("search: %+v %v", out, err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > searchFileBytes*5/4 {
		t.Fatalf("a search of a %d byte file allocated %d", searchFileBytes, allocated)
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
	out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "hit"})
	if err != nil || len(out.Matches) != 1 || out.Matches[0].Path != "visible.md" {
		t.Fatalf("filtered search: %+v %v", out, err)
	}
	for _, test := range []struct{ path, code string }{{"private.md", "WORKSPACE_PATH_REFUSED"}, {".env", "WORKSPACE_PATH_REFUSED"}, {".SSH", "WORKSPACE_PATH_REFUSED"}, {"link.md", "WORKSPACE_PATH_REFUSED"}, {"hard.md", "WORKSPACE_PATH_REFUSED"}, {"binary", "WORKSPACE_NOT_TEXT"}, {"invalid", "WORKSPACE_NOT_TEXT"}, {"absent", "WORKSPACE_NOT_FOUND"}} {
		out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: test.path, Pattern: "hit"})
		if out != nil {
			t.Fatalf("disclosed %s", test.path)
		}
		expectCode(t, err, test.code)
	}
	out, err = w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "ignored.md", Pattern: "hit"})
	if err != nil || len(out.Matches) != 1 {
		t.Fatal("explicit file failed to override ignore")
	}
	d.ExactFilePaths = []string{"visible.md"}
	out, err = w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "visible.md", Pattern: "hit"})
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
		out, err = w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: path, Pattern: "hit"})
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
	out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "hits.md", Pattern: "hit"})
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
	_, err = w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "oversized", Pattern: "hit"})
	expectCode(t, err, "WORKSPACE_FILE_TOO_LARGE")
	out, err = w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "absent"})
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
	out, err = w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "sub", Pattern: "hit"})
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
			out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "note.md", Pattern: "hit"})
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
	_, err := New(d.Root+"-home").Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "note.md", Pattern: "hit"})
	if err != nil {
		t.Fatalf("stale saved identity refused: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = New(d.Root+"-home").Search(ctx, store.SearchRequest{Workspace: d, RelativePath: "note.md", Pattern: "hit"})
	expectCode(t, err, "WORKSPACE_REQUEST_CANCELLED")
}
func TestSearchNativeDenialAliasesAndDirectorySwap(t *testing.T) {
	for _, test := range []struct{ name, deny string }{{"Café.md", "Café.md"}, {"STRASSE.md", "Straße.md"}} {
		t.Run(test.name, func(t *testing.T) {
			d := fixture(t)
			put(t, d, test.name, []byte("hit"))
			d.DeniedPaths = []string{test.deny}
			out, err := New(d.Root+"-home").Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "hit"})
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
	out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "sub", Pattern: "hit"})
	if out != nil {
		t.Fatal("swapped subtree disclosed")
	}
	expectCode(t, err, "WORKSPACE_RACE_DETECTED")
}
func TestSearchNativeOutputByteBudget(t *testing.T) {
	d := fixture(t)
	// Names and the full path stay below macOS NAME_MAX/PATH_MAX. Three Unicode
	// components plus the excerpts still exhaust the ASCII-escaped response
	// budget before the 100-result ceiling.
	parts := make([]string, 3)
	for i := range parts {
		parts[i] = strings.Repeat("🌊", 50)
	}
	nested := filepath.Join(append([]string{d.Root}, parts...)...)
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	long := "note.md"
	text := strings.Repeat(strings.Repeat("🌊", 490)+"hit\n", 100)
	if err := os.WriteFile(filepath.Join(nested, long), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := New(d.Root+"-home").Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "hit"})
	if err != nil || !out.ResultLimited || out.ScanLimited || len(out.Matches) >= 100 || len(out.Matches) == 0 {
		t.Fatalf("serialized bound: %+v %v", out, err)
	}
	charged := 0
	for _, m := range out.Matches {
		charged += searchMatchBytes(m)
	}
	if charged > searchOutputBytes {
		t.Fatal("overflowed response envelope")
	}
}

func TestSearchPureFileAndTotalByteBounds(t *testing.T) {
	for _, test := range []struct {
		size                       int64
		explicit, allowed, limited bool
		code                       string
	}{
		{0, true, true, false, ""}, {searchFileBytes, true, true, false, ""},
		{searchFileBytes + 1, true, false, false, "WORKSPACE_FILE_TOO_LARGE"},
		{searchFileBytes + 1, false, false, true, ""}, {-1, true, false, false, "WORKSPACE_RACE_DETECTED"},
	} {
		s := pureSearch(t, "hit")
		allowed, err := s.allowBytes(test.size, searchFileBytes, test.explicit)
		if allowed != test.allowed || s.result.ScanLimited != test.limited {
			t.Fatalf("size bound %+v", test)
		}
		if test.code != "" {
			expectCode(t, err, test.code)
		} else if err != nil {
			t.Fatal(err)
		}
	}
	s := pureSearch(t, "hit")
	s.bytes = searchTotalBytes - 1
	allowed, err := s.allowBytes(2, searchFileBytes, false)
	if err != nil || allowed || !s.stop || !s.result.ScanLimited || s.result.ResultLimited {
		t.Fatal("total byte budget")
	}
	s = pureSearch(t, "hit")
	s.bytes = searchTotalBytes
	allowed, err = s.allowBytes(0, searchFileBytes, false)
	if err != nil || !allowed || s.result.ScanLimited {
		t.Fatal("empty file charged bytes")
	}
	for _, depth := range []int{searchDepth + 1, 0} {
		s := pureSearch(t, "hit")
		if depth == 0 {
			s.directories = searchDirectories
		}
		if err := s.directory(-1, nil, nil, depth); err != nil || !s.result.ScanLimited || s.result.ResultLimited {
			t.Fatal("scan bound touched directory or lost flag")
		}
	}
	// HTML characters do not consume six bytes each in Python ensure_ascii JSON.
	ascii := searchMatchBytes(store.SearchMatch{Path: "note.md", Line: 1, Text: "abc"})
	if got := searchMatchBytes(store.SearchMatch{Path: "note.md", Line: 1, Text: "<>&"}); got != ascii {
		t.Fatal("HTML escaping altered output budget")
	}
	if got := searchMatchBytes(store.SearchMatch{Path: "note.md", Line: 1, Text: "\u2028"}); got-ascii != 3 {
		t.Fatal("U+2028 was charged twice")
	}
}

// A .gitignore that changes or goes away while it is read never means "no
// rules": what it may cover is not searched.
func TestSearchNativeChangedIgnoreKeepsItsFilesOut(t *testing.T) {
	changes := map[string]func(string) error{
		"rewritten": func(path string) error { return os.WriteFile(path, []byte("secret.md\nother\n"), 0600) },
		"removed":   os.Remove,
	}
	for _, place := range []struct {
		name, ignore, secret string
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
				out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: "app", Pattern: "hit"})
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
	out, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "hit"})
	if err != nil || found(out) != "visible.md" || !out.ScanLimited {
		t.Fatalf("searched without its rules: %+v %v", out, err)
	}
}

// A file with a second name is left out, and the result says so.
func TestSearchNativeHardLinkedFileIsAGap(t *testing.T) {
	d := fixture(t)
	put(t, d, "hard.md", []byte("hit"))
	if err := os.Link(filepath.Join(d.Root, "hard.md"), filepath.Join(d.Root, "hard2.md")); err != nil {
		t.Fatal(err)
	}
	out, err := New(d.Root+"-home").Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "hit"})
	if err != nil || len(out.Matches) != 0 || !out.ScanLimited {
		t.Fatalf("a file left out reads as absent: %+v %v", out, err)
	}
}
