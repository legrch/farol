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
	"github.com/legrch/farol/tests/support/rootfixture"
)

// Disposable native directories: this is filesystem evidence, not a provider test.
func TestInspectAcceptsChangingChildrenWithoutListingThem(t *testing.T) {
	d := rootfixture.Descriptor(t)
	w := New(d.Root + "-home")
	w.afterRead = func() { rootfixture.Put(t, d, "new-child", []byte("changed during inspection")) }
	result, err := w.Inspect(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	if err != nil || result == nil || result.ApprovedRoot != d.ApprovedRoot || result.RelativePath != "." {
		t.Fatalf("inspection: %+v %v", result, err)
	}
}

func TestInspectRejectsDirectoryReplacement(t *testing.T) {
	for _, relative := range []string{".", "child"} {
		t.Run(relative, func(t *testing.T) {
			d := rootfixture.Descriptor(t)
			target := d.Root
			if relative != "." {
				target = filepath.Join(d.Root, relative)
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
			}
			w := New(d.Root + "-home")
			w.afterRead = func() {
				if err := os.Rename(target, target+"-previous"); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.RemoveAll(target + "-previous") })
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
			}
			out, err := w.Inspect(context.Background(), clientport.ListParams{
				Workspace:    d,
				RelativePath: relative,
			})
			if out != nil {
				t.Fatalf("replaced directory disclosed: %+v", out)
			}
			rootfixture.Code(t, err, "WORKSPACE_ROOT_CHANGED")
		})
	}
}

func TestInspectRejectsSymlinkDeniedPathAndCancellation(t *testing.T) {
	d := rootfixture.Descriptor(t)
	if err := os.Mkdir(filepath.Join(d.Root, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("child", filepath.Join(d.Root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{"link", "../outside", "child"} {
		selected := d
		selected.DeniedPaths = []string{"child"}
		out, err := New(d.Root+"-home").Inspect(context.Background(), clientport.ListParams{
			Workspace:    selected,
			RelativePath: relative,
		})
		if err == nil || out != nil {
			t.Fatalf("unsafe inspection accepted %s: %+v %v", relative, out, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := New(d.Root+"-home").Inspect(ctx, clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	if out != nil {
		t.Fatal("cancelled inspection disclosed")
	}
	rootfixture.Code(t, err, "WORKSPACE_REQUEST_CANCELLED")
}

func TestInspectRejectsAccessBoundaryChange(t *testing.T) {
	d := rootfixture.Descriptor(t)
	w := New(d.Root + "-home")
	w.afterRead = func() {
		if err := os.Chmod(d.Root, 0500); err != nil {
			t.Fatal(err)
		}
	}
	out, err := w.Inspect(context.Background(), clientport.ListParams{
		Workspace:    d,
		RelativePath: ".",
	})
	if out != nil {
		t.Fatal("changed access disclosed")
	}
	rootfixture.Code(t, err, "WORKSPACE_ROOT_CHANGED")
}

// Path-bound approval (owner decision 2026-11-22): with a saved pair from
// before a renumbering reboot, Inspect still succeeds and reports the
// approved root's live identity as this operation's witness, keeping the
// saved pair only as the approval record.
func TestInspectReportsLiveApprovedRootWitnessForStaleSavedPair(t *testing.T) {
	d := rootfixture.Descriptor(t)
	live := d.ApprovedRoot
	d.ApprovedRoot.Device, d.ApprovedRoot.Inode = "1", "1"
	binding, err := New(d.Root+"-home").Inspect(context.Background(), clientport.ListParams{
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
			base := rootfixture.Descriptor(t)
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
				var out *clientport.ReadResult
				out, err = w.Read(context.Background(), clientport.ReadParams{
					Workspace:    d,
					RelativePath: "AGENTS.md",
				})
				if out != nil {
					t.Fatal("read over a replaced ancestor disclosed")
				}
			} else {
				var out *clientport.DirectoryBinding
				out, err = w.Inspect(context.Background(), clientport.ListParams{
					Workspace:    d,
					RelativePath: ".",
				})
				if out != nil {
					t.Fatal("inspection over a replaced ancestor disclosed")
				}
			}
			rootfixture.Code(t, err, "WORKSPACE_ROOT_CHANGED")
		})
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
			d := rootfixture.Descriptor(t)
			rootfixture.Put(t, d, "note.md", []byte("disposable"))
			if err := os.Chmod(d.Root, test.mode); err != nil {
				t.Fatal(err)
			}
			w := New(d.Root + "-home")
			binding, err := w.Inspect(context.Background(), clientport.ListParams{
				Workspace:    d,
				RelativePath: ".",
			})
			if err != nil || binding == nil || binding.WritableByOthers != test.writable {
				t.Fatalf("inspect: %+v %v", binding, err)
			}
			listed, err := w.List(context.Background(), clientport.ListParams{
				Workspace:    d,
				RelativePath: ".",
			})
			if err != nil || listed.Binding == nil || listed.Binding.WritableByOthers != test.writable {
				t.Fatalf("list: %+v %v", listed, err)
			}
			read, err := w.Read(context.Background(), clientport.ReadParams{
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
			_, err := w.Inspect(context.Background(), clientport.ListParams{
				Workspace:    d,
				RelativePath: ".",
			})
			return err
		},
		"list": func() error {
			_, err := w.List(context.Background(), clientport.ListParams{
				Workspace:    d,
				RelativePath: ".",
			})
			return err
		},
		"read": func() error {
			_, err := w.Read(context.Background(), clientport.ReadParams{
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
