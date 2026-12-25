//go:build darwin || linux

package recovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	recoverydomain "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// recoveryRoot is a disposable private directory under the test's temporary
// directory with its exact identity. Fixture limits: no profile, claim, lock
// holder or Farol state exists.
func recoveryRoot(t *testing.T, parent, name string) profile.Root {
	t.Helper()
	if parent == "" {
		var err error
		if parent, err = filepath.EvalSymlinks(t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(parent, name)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return statRoot(t, path)
}

func statRoot(t *testing.T, path string) profile.Root {
	t.Helper()
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		t.Fatal(err)
	}
	return profile.Root{Path: path, ProfileID: "p1", Device: uint64(s.Dev), Inode: uint64(s.Ino), OwnerUID: s.Uid, Mode: 0700}
}

func writePrivate(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
}

func refused(err error) bool { return errors.Is(err, profile.Refused) }

func TestDirectoryRequiresTheExactPrivateInventory(t *testing.T) {
	expected := map[string]uint32{"chat-lifecycle.json": unix.S_IFREG, "chat-handoff.claim": unix.S_IFREG, "chat-results": unix.S_IFDIR}
	build := func(t *testing.T) profile.Root {
		root := recoveryRoot(t, "", "chat")
		writePrivate(t, filepath.Join(root.Path, "chat-lifecycle.json"), "{}")
		writePrivate(t, filepath.Join(root.Path, "chat-handoff.claim"), "")
		if err := os.Mkdir(filepath.Join(root.Path, "chat-results"), 0700); err != nil {
			t.Fatal(err)
		}
		return statRoot(t, root.Path)
	}
	if err := Directory(context.Background(), build(t), expected); err != nil {
		t.Fatal("exact inventory refused", err)
	}
	if err := Directory(context.Background(), recoveryRoot(t, "", "empty"), map[string]uint32{}); err != nil {
		t.Fatal("empty inventory refused", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, fault := range map[string]func(*testing.T, profile.Root) (context.Context, profile.Root, map[string]uint32){
		"extra entry": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			writePrivate(t, filepath.Join(r.Path, "unknown"), "")
			return context.Background(), r, expected
		},
		"missing entry": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			if err := os.Remove(filepath.Join(r.Path, "chat-lifecycle.json")); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r, expected
		},
		"wrong kind": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			return context.Background(), r, map[string]uint32{"chat-lifecycle.json": unix.S_IFDIR, "chat-handoff.claim": unix.S_IFREG, "chat-results": unix.S_IFDIR}
		},
		"public file": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			if err := os.Chmod(filepath.Join(r.Path, "chat-lifecycle.json"), 0644); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r, expected
		},
		"public directory entry": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			if err := os.Chmod(filepath.Join(r.Path, "chat-results"), 0755); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r, expected
		},
		"linked file": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			if err := os.Link(filepath.Join(r.Path, "chat-lifecycle.json"), filepath.Join(filepath.Dir(r.Path), "second")); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r, expected
		},
		"symlink entry": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			if err := os.Remove(filepath.Join(r.Path, "chat-lifecycle.json")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("chat-handoff.claim", filepath.Join(r.Path, "chat-lifecycle.json")); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r, expected
		},
		"nonempty claim": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			writePrivate(t, filepath.Join(r.Path, "chat-handoff.claim"), "x")
			return context.Background(), r, expected
		},
		"public root": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			if err := os.Chmod(r.Path, 0755); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r, expected
		},
		"other identity": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			r.Inode++
			return context.Background(), r, expected
		},
		"other owner": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			r.OwnerUID++
			return context.Background(), r, expected
		},
		"symlinked root": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			link := filepath.Join(filepath.Dir(r.Path), "link")
			if err := os.Symlink(r.Path, link); err != nil {
				t.Fatal(err)
			}
			r.Path = link
			return context.Background(), r, expected
		},
		"absent root": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			r.Path = filepath.Join(r.Path, "absent")
			return context.Background(), r, expected
		},
		"cancelled": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			return cancelled, r, expected
		},
		"oversized expectation": func(t *testing.T, r profile.Root) (context.Context, profile.Root, map[string]uint32) {
			large := make(map[string]uint32, 2053)
			for n := range 2053 {
				large[fmt.Sprint(n)] = unix.S_IFREG
			}
			return context.Background(), r, large
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, root, names := fault(t, build(t))
			if err := Directory(ctx, root, names); !refused(err) {
				t.Fatalf("Directory = %v, want %v", err, profile.Refused)
			}
		})
	}
}

func TestNamespacesRequireAllThreeExactRoots(t *testing.T) {
	build := func(t *testing.T, steps int) (profile.Root, profile.Root, profile.Root) {
		parent, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		computer, chat, task := recoveryRoot(t, parent, "computer"), recoveryRoot(t, parent, "chat"), recoveryRoot(t, parent, "task")
		for _, name := range []string{"computer-access.json", "computer-access.lock", ".mutation-writer.lock"} {
			writePrivate(t, filepath.Join(computer.Path, name), "")
		}
		for _, name := range []string{"chat-lifecycle.claim", "chat-lifecycle.json", "chat-handoff.claim"} {
			writePrivate(t, filepath.Join(chat.Path, name), "")
		}
		for n := 1; n <= steps; n++ {
			writePrivate(t, filepath.Join(chat.Path, fmt.Sprintf("chat-handoff-%04d.attempt", n)), "a")
			writePrivate(t, filepath.Join(chat.Path, fmt.Sprintf("chat-handoff-%04d.commit", n)), "c")
		}
		for _, dir := range []string{filepath.Join(computer.Path, "mutations"), filepath.Join(chat.Path, "chat-results")} {
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		return statRoot(t, computer.Path), statRoot(t, chat.Path), statRoot(t, task.Path)
	}
	computer, chat, task := build(t, 2)
	if err := Namespaces(context.Background(), computer, chat, task, 2); err != nil {
		t.Fatal("exact namespaces refused", err)
	}
	for _, steps := range []int{0, 1, 3, 1025} {
		if err := Namespaces(context.Background(), computer, chat, task, steps); !refused(err) {
			t.Fatalf("steps %d = %v", steps, err)
		}
	}
	for _, place := range []string{"task", "computer", "chat"} {
		computer, chat, task := build(t, 1)
		path := map[string]string{"task": task.Path, "computer": computer.Path, "chat": chat.Path}[place]
		writePrivate(t, filepath.Join(path, "unknown"), "")
		if err := Namespaces(context.Background(), statRoot(t, computer.Path), statRoot(t, chat.Path), statRoot(t, task.Path), 1); !refused(err) {
			t.Fatalf("unknown %s entry = %v", place, err)
		}
	}
}

func TestWithTaskHoldsTheEmptyTaskAcrossTheVisitor(t *testing.T) {
	root := recoveryRoot(t, "", "task")
	visits := 0
	sentinel := errors.New("visitor")
	if err := WithTask(context.Background(), root, func() error { visits++; return sentinel }); !errors.Is(err, sentinel) || visits != 1 {
		t.Fatal(err, visits)
	}
	if err := WithTask(context.Background(), root, func() error {
		writePrivate(t, filepath.Join(root.Path, "late"), "")
		return nil
	}); !refused(err) {
		t.Fatal("late Task entry accepted", err)
	}
	other := recoveryRoot(t, "", "other")
	other.Inode++
	for name, call := range map[string]func() error{
		"nil visitor": func() error { return WithTask(context.Background(), recoveryRoot(t, "", "task"), nil) },
		"other identity": func() error {
			return WithTask(context.Background(), other, func() error { t.Fatal("visited"); return nil })
		},
		"entry before": func() error {
			r := recoveryRoot(t, "", "task")
			writePrivate(t, filepath.Join(r.Path, "pending"), "")
			return WithTask(context.Background(), r, func() error { t.Fatal("visited"); return nil })
		},
	} {
		if err := call(); !refused(err) {
			t.Fatalf("%s = %v", name, err)
		}
	}
}

// Both complete scans share one retained directory baseline: a Task entry
// created and removed at either boundary of either scan is caught.
func TestWithTaskBaselineSpansBothScanBoundaries(t *testing.T) {
	for _, boundary := range []string{"before-first", "after-first", "before-final", "after-final"} {
		t.Run(boundary, func(t *testing.T) {
			root := recoveryRoot(t, "", "task")
			calls := 0
			change := func() {
				p := filepath.Join(root.Path, "transient-task")
				if err := os.WriteFile(p, []byte("retained"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
			}
			err := withTaskInventory(context.Background(), root, func() error { return nil }, func() error {
				calls++
				before := (calls == 1 && boundary == "before-first") || (calls == 2 && boundary == "before-final")
				after := (calls == 1 && boundary == "after-first") || (calls == 2 && boundary == "after-final")
				if before {
					change()
				}
				err := Directory(context.Background(), root, map[string]uint32{})
				if after {
					change()
				}
				return err
			})
			if err == nil || calls != 2 {
				t.Fatal("scan gap hid transient task membership", calls, err)
			}
		})
	}
}

// A closed Computer root holds its fixed names and may hold what Computer's
// writers add to them, each judged like a fixed one.
func TestComputerDirectoryAdmitsWhatItsWritersAdd(t *testing.T) {
	build := func(t *testing.T, added ...string) profile.Root {
		root := recoveryRoot(t, "", "computer")
		for name, kind := range recoverydomain.ComputerNames() {
			path := filepath.Join(root.Path, name)
			if kind == recoverydomain.Directory {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				continue
			}
			writePrivate(t, path, "")
		}
		for _, name := range added {
			writePrivate(t, filepath.Join(root.Path, name), "{}")
		}
		return statRoot(t, root.Path)
	}
	used := []string{"computer-stop-prerequisite.json", "computer-stop-prerequisite.present", ".computer-access-first.tmp"}
	if err := computerDirectory(context.Background(), build(t, used...)); err != nil {
		t.Fatal("a used root is refused", err)
	}
	if err := computerDirectory(context.Background(), build(t, "computer-transition.json")); !refused(err) {
		t.Fatal("an unnamed file is admitted", err)
	}
	public := build(t, used...)
	if err := os.Chmod(filepath.Join(public.Path, used[0]), 0644); err != nil {
		t.Fatal(err)
	}
	if err := computerDirectory(context.Background(), public); !refused(err) {
		t.Fatal("a public record is admitted", err)
	}
	// A journal and its witness go together; a first write stands for one.
	for _, half := range used[:2] {
		if err := computerDirectory(context.Background(), build(t, half)); !refused(err) {
			t.Fatal("half a pair is admitted", half, err)
		}
	}
	if err := computerDirectory(context.Background(), build(t, used[1], ".computer-stop-prerequisite-first.tmp")); err != nil {
		t.Fatal("a first write beside its witness is refused", err)
	}
	directory := build(t, used[1])
	if err := os.Mkdir(filepath.Join(directory.Path, used[0]), 0700); err != nil {
		t.Fatal(err)
	}
	if err := computerDirectory(context.Background(), directory); !refused(err) {
		t.Fatal("a directory under a record's name is admitted", err)
	}
}
