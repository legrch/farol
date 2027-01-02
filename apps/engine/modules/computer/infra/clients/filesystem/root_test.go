package filesystem

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

func TestNativeRootBoundaryRejectsFilesystemRootBeforeDisclosure(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*clientport.Descriptor)
	}{
		{"selected root", func(d *clientport.Descriptor) { d.Root, d.ApprovedRoot.Path = "/", "/" }},
		{"approved ancestor", func(d *clientport.Descriptor) { d.ApprovedRoot.Path = "/" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := fixture(t)
			put(t, d, "note.md", []byte("disposable"))
			home := d.Root + "-home"
			test.change(&d)
			w := New(home)
			w.afterRead = func() { t.Fatal("unsupported root reached native disclosure") }
			read, err := w.Read(context.Background(), clientport.ReadRequest{
				Workspace:    d,
				RelativePath: "note.md",
			})
			if read != nil {
				t.Fatal("unsupported native root disclosed a read response")
			}
			expectCode(t, err, "WORKSPACE_INVALID_REQUEST")
			listed, err := w.List(context.Background(), clientport.ListRequest{
				Workspace:    d,
				RelativePath: ".",
			})
			if listed != nil {
				t.Fatal("unsupported native root disclosed a list response")
			}
			expectCode(t, err, "WORKSPACE_INVALID_REQUEST")
		})
	}
}

func TestReadRechecksNamedRootAfterNativeYield(t *testing.T) {
	d := fixture(t)
	put(t, d, "note.md", []byte("before"))
	w := New(d.Root + "-home")
	moved := d.Root + "-retained"
	t.Cleanup(func() { os.RemoveAll(moved) })
	w.afterRead = func() {
		if err := os.Rename(d.Root, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(d.Root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	out, err := w.Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if out != nil {
		t.Fatal("stale root disclosed")
	}
	expectCode(t, err, "WORKSPACE_ROOT_CHANGED")
}

// Path-bound approval (owner decision 2026-11-22): with a saved pair from
// before a renumbering reboot, Inspect still succeeds and reports the
// approved root's live identity as this operation's witness, keeping the
// saved pair only as the approval record.
func TestInspectReportsLiveApprovedRootWitnessForStaleSavedPair(t *testing.T) {
	d := fixture(t)
	live := d.ApprovedRoot
	d.ApprovedRoot.Device, d.ApprovedRoot.Inode = "1", "1"
	binding, err := New(d.Root+"-home").Inspect(context.Background(), clientport.ListRequest{
		Workspace:    d,
		RelativePath: ".",
	})
	if err != nil || binding == nil {
		t.Fatalf("stale saved pair refused: %v", err)
	}
	if binding.ApprovedRoot != d.ApprovedRoot {
		t.Fatalf("approval record changed: %+v", binding.ApprovedRoot)
	}
	if binding.ApprovedPhysical != live || binding.Physical != live {
		t.Fatalf("live witness missing: approved %+v, physical %+v, want %+v", binding.ApprovedPhysical, binding.Physical, live)
	}
}

// A narrowed operation (effective root below the approved ancestor) must
// refuse when the ancestor is replaced while the effective subtree keeps its
// identity: the same subtree moved under a different approved directory.
func TestNarrowedReadAndInspectRefuseReplacedApprovedAncestor(t *testing.T) {
	for _, op := range []string{"read", "inspect"} {
		t.Run(op, func(t *testing.T) {
			base := fixture(t)
			approved := filepath.Join(base.Root, "approved")
			sub := filepath.Join(approved, "sub")
			if err := os.MkdirAll(sub, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(sub, "AGENTS.md"), []byte("rules"), 0600); err != nil {
				t.Fatal(err)
			}
			var info unix.Stat_t
			if err := unix.Lstat(approved, &info); err != nil {
				t.Fatal(err)
			}
			d := clientport.Descriptor{
				WorkspaceID: "fixture",
				Root:        sub,
				ApprovedRoot: workspace.Root{
					Path:   approved,
					Device: strconv.FormatUint(uint64(info.Dev), 10),
					Inode:  strconv.FormatUint(uint64(info.Ino), 10),
				},
			}
			w := New(base.Root + "-home")
			w.afterRead = func() {
				previous := approved + "-previous"
				if err := os.Rename(approved, previous); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(approved, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(previous, "sub"), sub); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			if op == "read" {
				var out *clientport.ReadResponse
				out, err = w.Read(context.Background(), clientport.ReadRequest{
					Workspace:    d,
					RelativePath: "AGENTS.md",
				})
				if out != nil {
					t.Fatal("read over a replaced ancestor disclosed")
				}
			} else {
				var out *clientport.DirectoryBinding
				out, err = w.Inspect(context.Background(), clientport.ListRequest{
					Workspace:    d,
					RelativePath: ".",
				})
				if out != nil {
					t.Fatal("inspection over a replaced ancestor disclosed")
				}
			}
			expectCode(t, err, "WORKSPACE_ROOT_CHANGED")
		})
	}
}

func TestReadReportsLiveRootWitness(t *testing.T) {
	d := fixture(t)
	put(t, d, "note.md", []byte("text"))
	live := d.ApprovedRoot
	d.ApprovedRoot.Device, d.ApprovedRoot.Inode = "1", "1"
	out, err := New(d.Root+"-home").Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "note.md",
	})
	if err != nil || out == nil || out.Physical != live || out.ApprovedPhysical != live {
		t.Fatalf("read witness missing or stale: %+v %v", out, err)
	}
}

// A missing file read from a temporarily swapped tree must not be reported as
// missing from the approved tree: the root recheck runs on negative results.
func TestReadMissingFromSwappedTreeReportsRootChange(t *testing.T) {
	d := fixture(t)
	put(t, d, "AGENTS.md", []byte("rules"))
	original, swapped := d.Root+"-original", d.Root+"-swapped"
	t.Cleanup(func() { _ = os.RemoveAll(original); _ = os.RemoveAll(swapped) })
	// Tree B (empty) sits at the path when the read opens its root ...
	if err := os.Rename(d.Root, original); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(d.Root, 0700); err != nil {
		t.Fatal(err)
	}
	w := New(d.Root + "-home")
	// ... and the approved tree A is back before the read reports.
	w.beforeTarget = func() {
		if err := os.Rename(d.Root, swapped); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(original, d.Root); err != nil {
			t.Fatal(err)
		}
	}
	out, err := w.Read(context.Background(), clientport.ReadRequest{
		Workspace:    d,
		RelativePath: "AGENTS.md",
	})
	if out != nil {
		t.Fatal("swapped tree disclosed")
	}
	expectCode(t, err, "WORKSPACE_ROOT_CHANGED")
}

// foreignOwnedRoot describes /usr, a directory the current user does not own on
// any supported host. It is unavailable to a process that runs as root.
func foreignOwnedRoot(t *testing.T) clientport.Descriptor {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("running as root: no system directory is foreign-owned")
	}
	var info unix.Stat_t
	if err := unix.Lstat("/usr", &info); err != nil || info.Uid == uint32(os.Getuid()) || info.Mode&unix.S_IFMT != unix.S_IFDIR {
		t.Skip("/usr is not a foreign-owned directory on this host")
	}
	return clientport.Descriptor{
		WorkspaceID: "foreign",
		Root:        "/usr",
		ApprovedRoot: workspace.Root{
			Path:   "/usr",
			Device: strconv.FormatUint(uint64(info.Dev), 10),
			Inode:  strconv.FormatUint(info.Ino, 10),
		},
	}
}

// Owner decision D49 (2026-11-25): a workspace root owned by the current user is
// allowed even when other local users can write to it, and is marked so the UI
// can warn. Ownership by another user stays refused.
func TestWorkspaceRootWritableByOthersIsAllowedAndMarked(t *testing.T) {
	for _, test := range []struct {
		mode     os.FileMode
		writable bool
	}{{0700, false}, {0755, false}, {0770, true}, {0775, true}, {0707, true}, {0777, true}} {
		t.Run(test.mode.String(), func(t *testing.T) {
			d := fixture(t)
			put(t, d, "note.md", []byte("disposable"))
			if err := os.Chmod(d.Root, test.mode); err != nil {
				t.Fatal(err)
			}
			w := New(d.Root + "-home")
			binding, err := w.Inspect(context.Background(), clientport.ListRequest{
				Workspace:    d,
				RelativePath: ".",
			})
			if err != nil || binding == nil || binding.WritableByOthers != test.writable {
				t.Fatalf("inspect: %+v %v", binding, err)
			}
			listed, err := w.List(context.Background(), clientport.ListRequest{
				Workspace:    d,
				RelativePath: ".",
			})
			if err != nil || listed.Binding == nil || listed.Binding.WritableByOthers != test.writable {
				t.Fatalf("list: %+v %v", listed, err)
			}
			read, err := w.Read(context.Background(), clientport.ReadRequest{
				Workspace:    d,
				RelativePath: "note.md",
			})
			if err != nil || read.Text != "disposable" {
				t.Fatalf("read: %+v %v", read, err)
			}
		})
	}
}

func TestWorkspaceRootOwnedByAnotherUserIsStillRefused(t *testing.T) {
	d := foreignOwnedRoot(t)
	w := New(d.Root + "-home")
	for name, call := range map[string]func() error{
		"inspect": func() error {
			_, err := w.Inspect(context.Background(), clientport.ListRequest{
				Workspace:    d,
				RelativePath: ".",
			})
			return err
		},
		"list": func() error {
			_, err := w.List(context.Background(), clientport.ListRequest{
				Workspace:    d,
				RelativePath: ".",
			})
			return err
		},
		"read": func() error {
			_, err := w.Read(context.Background(), clientport.ReadRequest{
				Workspace:    d,
				RelativePath: "note.md",
			})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			var failure *domain.AuthorityFailure
			err := call()
			if !errors.As(err, &failure) || failure.Code != "WORKSPACE_PATH_REFUSED" || failure.Stage != "root" || failure.Reason != "unsafe_root" {
				t.Fatalf("foreign-owned root accepted or misclassified: %v", err)
			}
		})
	}
}

// A request names the approved folder it is inside, with its identity.
func TestReadersRefuseARootWithoutItsApproval(t *testing.T) {
	for name, change := range map[string]func(*clientport.Descriptor){
		"no approved folder":       func(d *clientport.Descriptor) { d.ApprovedRoot = workspace.Root{} },
		"no identity":              func(d *clientport.Descriptor) { d.ApprovedRoot.Device, d.ApprovedRoot.Inode = "", "" },
		"root above the approved":  func(d *clientport.Descriptor) { d.Root = filepath.Dir(d.Root) },
		"root beside the approved": func(d *clientport.Descriptor) { d.ApprovedRoot.Path += "-other" },
	} {
		t.Run(name, func(t *testing.T) {
			d := fixture(t)
			put(t, d, "note.md", []byte("text"))
			change(&d)
			w := New("/synthetic-home")
			read, err := w.Read(context.Background(), clientport.ReadRequest{
				Workspace:    d,
				RelativePath: "note.md",
			})
			expectCode(t, err, "WORKSPACE_INVALID_REQUEST")
			listed, err := w.List(context.Background(), clientport.ListRequest{
				Workspace:    d,
				RelativePath: ".",
			})
			expectCode(t, err, "WORKSPACE_INVALID_REQUEST")
			found, err := w.Search(context.Background(), clientport.SearchRequest{
				Workspace:    d,
				RelativePath: ".",
				Pattern:      "text",
			})
			expectCode(t, err, "WORKSPACE_INVALID_REQUEST")
			if read != nil || listed != nil || found != nil {
				t.Fatal("disclosed", read, listed, found)
			}
		})
	}
}
