//go:build darwin || linux

package filesystem

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"golang.org/x/sys/unix"
)

type metadataEntry struct{ Path, Kind, Text, Target, Mode string }

type metadataRow struct {
	Name            string
	HistoryApproved bool
	Entries         []metadataEntry
	Metadata        *authority.GitMetadata
}

// What this owner calls each case the TypeScript one answers with null: "" is
// "nothing to approve", a code is a layout or a folder that is not followed.
var metadataRefusals = map[string]string{
	"no repository":   "",
	"bare repository": "",
	"primary checkout without history approval":     "",
	"worktree name ending in a no-break space":      "WORKSPACE_PATH_REFUSED",
	"commondir of 4097 bytes":                       "WORKSPACE_FILE_TOO_LARGE",
	"submodule":                                     "WORKSPACE_PATH_REFUSED",
	"broken git file":                               "WORKSPACE_PATH_REFUSED",
	"empty git file":                                "WORKSPACE_PATH_REFUSED",
	"pointer ending in CR LF":                       "WORKSPACE_PATH_REFUSED",
	"pointer with a second line":                    "WORKSPACE_PATH_REFUSED",
	"pointer with a trailing space":                 "WORKSPACE_PATH_REFUSED",
	"pointer to a missing directory":                "WORKSPACE_NOT_FOUND",
	"pointer through a path with a quote":           "WORKSPACE_PATH_REFUSED",
	"backlink to another checkout":                  "WORKSPACE_PATH_REFUSED",
	"backlink with two lines":                       "WORKSPACE_PATH_REFUSED",
	"commondir that is not the parent of worktrees": "WORKSPACE_PATH_REFUSED",
	"git directory outside worktrees":               "WORKSPACE_PATH_REFUSED",
	"git entry that is a link to a directory":       "WORKSPACE_PATH_REFUSED",
	"pointer through a link":                        "WORKSPACE_PATH_REFUSED",
	"git entry that is a pipe":                      "WORKSPACE_NOT_A_FILE",
	"root that the group can write":                 "WORKSPACE_PATH_REFUSED",
	"git file that cannot be read":                  "WORKSPACE_PATH_REFUSED",
	"pointer file that cannot be read":              "WORKSPACE_PATH_REFUSED",
	"git directory that cannot be opened":           "WORKSPACE_PATH_REFUSED",
	"git directory that others can write":           "WORKSPACE_PATH_REFUSED",
	"shared directory that the group can write":     "WORKSPACE_PATH_REFUSED",
}

// Rows whose name is absent on a case-sensitive disk and misspelled on one that
// folds case: the answer's kind follows the disk, and neither grants anything.
var metadataSpellings = map[string]bool{"pointer spelled in another case": true, "primary metadata spelled in another case": true}

func metadataRows(t *testing.T) []metadataRow {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/git-metadata-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct{ Cases []metadataRow }
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	return table.Cases
}

// metadataTree builds a row's entries and returns its base and measured root.
func metadataTree(t *testing.T, entries []metadataEntry) (string, workspace.Root) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(filepath.Join(base, "work"), 0o700))
	for _, entry := range entries {
		target := filepath.Join(base, entry.Path)
		must(os.MkdirAll(filepath.Dir(target), 0o700))
		switch entry.Kind {
		case "directory":
			must(os.MkdirAll(target, 0o700))
		case "file":
			must(os.WriteFile(target, []byte(strings.ReplaceAll(entry.Text, "{base}", base)), 0o600))
		case "link":
			must(os.Symlink(strings.ReplaceAll(entry.Target, "{base}", base), target))
		case "pipe":
			must(unix.Mkfifo(target, 0o600))
		default:
			t.Fatal("unknown entry kind", entry.Kind)
		}
		if entry.Mode != "" {
			mode, err := strconv.ParseUint(entry.Mode, 8, 32)
			must(err)
			must(os.Chmod(target, os.FileMode(mode)))
		}
	}
	return base, measure(t, filepath.Join(base, "work"))
}

func measure(t *testing.T, path string) workspace.Root {
	t.Helper()
	var info unix.Stat_t
	if err := unix.Lstat(path, &info); err != nil {
		t.Fatal(err)
	}
	return workspace.Root{Path: path, Device: strconv.FormatUint(uint64(info.Dev), 10), Inode: strconv.FormatUint(uint64(info.Ino), 10)}
}

func row(t *testing.T, name string) (string, workspace.Root) {
	t.Helper()
	for _, c := range metadataRows(t) {
		if c.Name == name {
			return metadataTree(t, c.Entries)
		}
	}
	t.Fatal("no golden row", name)
	return "", workspace.Root{}
}

// stillOpens reports an entry made unreadable that this user can open all the
// same, as root in a container does.
func stillOpens(base string, entries []metadataEntry) (string, bool) {
	for _, entry := range entries {
		if entry.Mode != "000" {
			continue
		}
		file, err := os.Open(filepath.Join(base, entry.Path))
		if err == nil {
			file.Close()
			return entry.Path, true
		}
	}
	return "", false
}

func searching() *metadataSearch { return &metadataSearch{uid: uint32(os.Getuid())} }

func refused(t *testing.T, got *authority.GitMetadata, err error, code string) {
	t.Helper()
	if got != nil {
		t.Fatalf("a refusal published %+v", *got)
	}
	expectCode(t, err, code)
}

func TestGitMetadataGoldenRows(t *testing.T) {
	rows, classified := metadataRows(t), 0
	for _, c := range rows {
		t.Run(c.Name, func(t *testing.T) {
			base, root := metadataTree(t, c.Entries)
			if name, open := stillOpens(base, c.Entries); open {
				// Still a row of the table: it counts as classified.
				if metadataRefusals[c.Name] != "" {
					classified++
				}
				t.Skipf("%s opens despite its mode, so this user cannot build the row", name)
			}
			got, err := GitMetadata(context.Background(), root, c.HistoryApproved)
			if c.Metadata != nil {
				want := authority.GitMetadata{
					GitDirectory:    strings.Replace(c.Metadata.GitDirectory, "{base}", base, 1),
					CommonDirectory: strings.Replace(c.Metadata.CommonDirectory, "{base}", base, 1),
				}
				if err != nil || got == nil || *got != want {
					t.Fatalf("got %+v, %v; want %+v", got, err, want)
				}
				return
			}
			if got != nil {
				t.Fatalf("TypeScript grants nothing, got %+v", *got)
			}
			if metadataSpellings[c.Name] {
				return
			}
			code, known := metadataRefusals[c.Name]
			if !known {
				t.Fatal("a null row has no classification")
			}
			classified++
			if code == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			expectCode(t, err, code)
		})
	}
	if classified != len(metadataRefusals) {
		t.Fatalf("classified %d null rows, the table names %d", classified, len(metadataRefusals))
	}
}

func TestGitMetadataRefusesPipesAndForeignBytes(t *testing.T) {
	admin := "main/.git/worktrees/work"
	for _, tc := range []struct {
		name, file, code string
		replace          func(t *testing.T, path string)
	}{
		{"commondir pipe", admin + "/commondir", "WORKSPACE_NOT_A_FILE", func(t *testing.T, path string) {
			if err := unix.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"backlink link", admin + "/gitdir", "WORKSPACE_PATH_REFUSED", func(t *testing.T, path string) {
			if err := os.Symlink("commondir", path); err != nil {
				t.Fatal(err)
			}
		}},
		{"missing commondir", admin + "/commondir", "WORKSPACE_PATH_REFUSED", func(*testing.T, string) {}},
		{"bytes that are not text", "work/.git", "WORKSPACE_NOT_TEXT", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("gitdir: ../\xff\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"group writable pointer", admin + "/commondir", "WORKSPACE_PATH_REFUSED", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("../..\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o620); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, root := row(t, "linked worktree with history approval")
			path := filepath.Join(base, tc.file)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			tc.replace(t, path)
			got, err := GitMetadata(context.Background(), root, true)
			refused(t, got, err, tc.code)
		})
	}
}

// A file that turns into a pipe after it was looked at is not waited for.
func TestGitMetadataDoesNotWaitForAPipeSwappedIn(t *testing.T) {
	base, root := row(t, "linked worktree with history approval")
	s := searching()
	s.listed = func(name string) {
		if name != "commondir" {
			return
		}
		path := filepath.Join(base, "main/.git/worktrees/work", name)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.discover(context.Background(), root, true)
	refused(t, got, err, "WORKSPACE_RACE_DETECTED")
}

// swapRoot puts another repository at the measured path and returns the undo.
func swapRoot(t *testing.T, root string) (swap, restore func()) {
	t.Helper()
	other, kept := root+"-other", root+"-kept"
	if err := os.MkdirAll(filepath.Join(other, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	rename := func(from, to string) {
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	return func() { rename(root, kept); rename(other, root) }, func() { rename(root, other); rename(kept, root) }
}

func once(do func()) func() {
	done := false
	return func() {
		if !done {
			done = true
			do()
		}
	}
}

func TestGitMetadataRefusesASwappedRoot(t *testing.T) {
	const name = "primary checkout with history approval"
	t.Run("before the call", func(t *testing.T) {
		_, root := row(t, name)
		swap, _ := swapRoot(t, root.Path)
		swap()
		got, err := GitMetadata(context.Background(), root, true)
		refused(t, got, err, "WORKSPACE_ROOT_CHANGED")
	})
	// Another tree stands at the path for one search only.
	t.Run("during one search and back", func(t *testing.T) {
		_, root := row(t, name)
		swap, restore := swapRoot(t, root.Path)
		s := searching()
		s.opening, s.found = once(swap), restore
		got, err := s.discover(context.Background(), root, true)
		refused(t, got, err, "WORKSPACE_RACE_DETECTED")
	})
	// Both searches agree on another tree: only the identity of the root they
	// opened tells it from the measured one.
	t.Run("during both searches and back", func(t *testing.T) {
		_, root := row(t, name)
		swap, restore := swapRoot(t, root.Path)
		s := searching()
		s.opening, s.confirmed = once(swap), restore
		got, err := s.discover(context.Background(), root, true)
		refused(t, got, err, "WORKSPACE_ROOT_CHANGED")
	})
	t.Run("after the reads", func(t *testing.T) {
		_, root := row(t, name)
		swap, _ := swapRoot(t, root.Path)
		s := searching()
		s.found = swap
		got, err := s.discover(context.Background(), root, true)
		refused(t, got, err, "WORKSPACE_ROOT_CHANGED")
	})
	t.Run("a finding of no repository", func(t *testing.T) {
		_, root := row(t, "no repository")
		swap, _ := swapRoot(t, root.Path)
		s := searching()
		s.found = swap
		got, err := s.discover(context.Background(), root, true)
		refused(t, got, err, "WORKSPACE_ROOT_CHANGED")
	})
	t.Run("removed", func(t *testing.T) {
		_, root := row(t, name)
		if err := os.RemoveAll(root.Path); err != nil {
			t.Fatal(err)
		}
		got, err := GitMetadata(context.Background(), root, true)
		refused(t, got, err, "WORKSPACE_ROOT_CHANGED")
	})
	t.Run("replaced by a link to itself", func(t *testing.T) {
		_, root := row(t, name)
		if err := os.Rename(root.Path, root.Path+"-kept"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(root.Path+"-kept", root.Path); err != nil {
			t.Fatal(err)
		}
		got, err := GitMetadata(context.Background(), root, true)
		refused(t, got, err, "WORKSPACE_ROOT_CHANGED")
	})
}

// Another user's folders are not followed. The test cannot own a second
// account, so it asks as one that owns nothing here.
func TestGitMetadataRefusesAnotherOwner(t *testing.T) {
	_, root := row(t, "primary checkout with history approval")
	s := &metadataSearch{uid: uint32(os.Getuid()) + 1}
	got, err := s.discover(context.Background(), root, true)
	refused(t, got, err, "WORKSPACE_PATH_REFUSED")
}

func TestGitMetadataRequest(t *testing.T) {
	_, root := row(t, "primary checkout with history approval")
	stopped, stop := context.WithCancel(context.Background())
	stop()
	for _, tc := range []struct {
		name, code string
		ctx        context.Context
		root       workspace.Root
	}{
		{"no context", "WORKSPACE_INVALID_REQUEST", nil, root},
		{"cancelled", "WORKSPACE_REQUEST_CANCELLED", stopped, root},
		{"relative", "WORKSPACE_INVALID_REQUEST", context.Background(), workspace.Root{Path: "work", Device: "1", Inode: "2"}},
		{"filesystem root", "WORKSPACE_INVALID_REQUEST", context.Background(), workspace.Root{Path: "/", Device: "1", Inode: "2"}},
		{"quoted", "WORKSPACE_INVALID_REQUEST", context.Background(), workspace.Root{Path: `/a"b`, Device: "1", Inode: "2"}},
		{"no device", "WORKSPACE_INVALID_REQUEST", context.Background(), workspace.Root{Path: root.Path, Inode: root.Inode}},
		{"no inode", "WORKSPACE_INVALID_REQUEST", context.Background(), workspace.Root{Path: root.Path, Device: root.Device}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := GitMetadata(tc.ctx, tc.root, true)
			refused(t, got, err, tc.code)
		})
	}
	t.Run("cancelled during the search", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		s := searching()
		s.found = cancel
		got, err := s.discover(ctx, root, true)
		refused(t, got, err, "WORKSPACE_REQUEST_CANCELLED")
	})
}

// replace puts the same bytes at the path as another file.
func replace(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".new", raw, 0o600); err != nil {
		t.Fatal(err)
	}
	move(t, path+".new", path)
}

func move(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func metaFolder(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

// Whatever changes under the root or beside it while it is read grants nothing.
func TestGitMetadataRefusesAChangeAfterTheReads(t *testing.T) {
	const primary, linked = "primary checkout with history approval", "linked worktree with history approval"
	admin := "main/.git/worktrees/work"
	for _, tc := range []struct {
		name, row string
		change    func(t *testing.T, base string)
	}{
		{"primary git directory replaced", primary, func(t *testing.T, base string) {
			move(t, filepath.Join(base, "work/.git"), filepath.Join(base, "kept"))
			metaFolder(t, filepath.Join(base, "work/.git"))
		}},
		{"repository appears", "no repository", func(t *testing.T, base string) {
			metaFolder(t, filepath.Join(base, "work/.git"))
		}},
		{"git directory replaced by a link", linked, func(t *testing.T, base string) {
			move(t, filepath.Join(base, admin), filepath.Join(base, "kept"))
			if err := os.Symlink(filepath.Join(base, "kept"), filepath.Join(base, admin)); err != nil {
				t.Fatal(err)
			}
		}},
		// The git directory and its files stay the same objects: only the shared
		// directory is another one.
		{"common directory replaced", linked, func(t *testing.T, base string) {
			common := filepath.Join(base, "main/.git")
			move(t, common, filepath.Join(base, "kept"))
			metaFolder(t, common)
			move(t, filepath.Join(base, "kept/worktrees"), filepath.Join(common, "worktrees"))
		}},
		{"pointer file replaced", linked, func(t *testing.T, base string) { replace(t, filepath.Join(base, "work/.git")) }},
		{"commondir replaced", linked, func(t *testing.T, base string) { replace(t, filepath.Join(base, admin, "commondir")) }},
		{"backlink replaced", linked, func(t *testing.T, base string) { replace(t, filepath.Join(base, admin, "gitdir")) }},
		{"backlink written again in place", linked, func(t *testing.T, base string) {
			path := filepath.Join(base, admin, "gitdir")
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(path, later, later); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, root := row(t, tc.row)
			s := searching()
			s.found = func() { tc.change(t, base) }
			got, err := s.discover(context.Background(), root, true)
			refused(t, got, err, "WORKSPACE_RACE_DETECTED")
		})
	}
}

// The inspection asks whichever producer the Computer composes.
func TestProducersDiscoverGitAlike(t *testing.T) {
	base, measured := row(t, "primary checkout with history approval")
	want := authority.GitMetadata{GitDirectory: filepath.Join(base, "work", ".git"), CommonDirectory: filepath.Join(base, "work", ".git")}
	for name, folders := range map[string]client.Folders{"one policy": &Client{}, "both policies": &Policies{}} {
		got, err := folders.GitMetadata(context.Background(), measured, true)
		if err != nil || got == nil || *got != want {
			t.Fatal(name, got, err)
		}
	}
}
