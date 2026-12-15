//go:build darwin

package recovery

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// Fixture limits: every root is a disposable private directory under the
// test's temporary directory. No Farol profile, claim, owner or process exists;
// a temporary directory whose ancestors cannot be qualified skips the Verify
// rows that need a qualified profile.

func emptyChat(t *testing.T) profile.Root {
	t.Helper()
	root := recoveryRoot(t, "", "chat")
	writePrivate(t, filepath.Join(root.Path, "chat-lifecycle.json"), "{}")
	if err := os.Mkdir(filepath.Join(root.Path, "chat-results"), 0700); err != nil {
		t.Fatal(err)
	}
	writePrivate(t, filepath.Join(root.Path, "chat-results", "record"), "result")
	return statRoot(t, root.Path)
}

func fileOf(t *testing.T, path, content string) File {
	t.Helper()
	var s unix.Stat_t
	if err := unix.Lstat(path, &s); err != nil {
		t.Fatal(err)
	}
	f := File{Device: uint64(s.Dev), Inode: s.Ino, Mode: uint32(s.Mode), OwnerUID: s.Uid}
	if content != "" || uint32(s.Mode)&unix.S_IFMT == unix.S_IFREG {
		f.SHA256 = sha256.Sum256([]byte(content))
	}
	return f
}

func TestArchiveFilesInventoriesTheExactEmptyChat(t *testing.T) {
	root := emptyChat(t)
	files, err := ArchiveFiles(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]File{
		"chat-lifecycle.json": fileOf(t, filepath.Join(root.Path, "chat-lifecycle.json"), "{}"),
		"chat-results":        fileOf(t, filepath.Join(root.Path, "chat-results"), ""),
		"chat-results/record": fileOf(t, filepath.Join(root.Path, "chat-results", "record"), "result"),
	}
	if len(files) != len(want) {
		t.Fatalf("files = %+v", files)
	}
	for name, file := range want {
		if files[name] != file {
			t.Fatalf("%s = %+v, want %+v", name, files[name], file)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, fault := range map[string]func(*testing.T, profile.Root) (context.Context, profile.Root){
		"other identity": func(t *testing.T, r profile.Root) (context.Context, profile.Root) {
			r.Inode++
			return context.Background(), r
		},
		"other owner": func(t *testing.T, r profile.Root) (context.Context, profile.Root) {
			r.OwnerUID++
			return context.Background(), r
		},
		"public root": func(t *testing.T, r profile.Root) (context.Context, profile.Root) {
			if err := os.Chmod(r.Path, 0755); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r
		},
		"other directory": func(t *testing.T, r profile.Root) (context.Context, profile.Root) {
			if err := os.Mkdir(filepath.Join(r.Path, "other"), 0700); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r
		},
		"nested directory": func(t *testing.T, r profile.Root) (context.Context, profile.Root) {
			if err := os.Mkdir(filepath.Join(r.Path, "chat-results", "chat-results"), 0700); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r
		},
		"public file": func(t *testing.T, r profile.Root) (context.Context, profile.Root) {
			if err := os.Chmod(filepath.Join(r.Path, "chat-lifecycle.json"), 0644); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r
		},
		"linked file": func(t *testing.T, r profile.Root) (context.Context, profile.Root) {
			if err := os.Link(filepath.Join(r.Path, "chat-lifecycle.json"), filepath.Join(filepath.Dir(r.Path), "second")); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r
		},
		"symlink": func(t *testing.T, r profile.Root) (context.Context, profile.Root) {
			if err := os.Symlink("chat-lifecycle.json", filepath.Join(r.Path, "link")); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r
		},
		"oversized file": func(t *testing.T, r profile.Root) (context.Context, profile.Root) {
			if err := os.WriteFile(filepath.Join(r.Path, "chat-lifecycle.json"), make([]byte, 1048577), 0600); err != nil {
				t.Fatal(err)
			}
			return context.Background(), r
		},
		"cancelled": func(t *testing.T, r profile.Root) (context.Context, profile.Root) {
			return cancelled, r
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, root := fault(t, emptyChat(t))
			if files, err := ArchiveFiles(ctx, root); err != handoff.Refused || files != nil {
				t.Fatalf("ArchiveFiles = %+v, %v", files, err)
			}
		})
	}
}

func TestPendingFileReadsTheExactIntent(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "go-core")
	if _, err := PendingFile(root); err != handoff.Refused {
		t.Fatal("absent intent", err)
	}
	writePrivate(t, PendingPath(root), `{"intent":1}`)
	got, err := PendingFile(root)
	if want := fileOf(t, PendingPath(root), `{"intent":1}`); err != nil || got != want {
		t.Fatalf("PendingFile = %+v, %v, want %+v", got, err, want)
	}
	for name, fault := range map[string]func(t *testing.T){
		"too short": func(t *testing.T) { writePrivate(t, PendingPath(root), "x") },
		"too long":  func(t *testing.T) { writePrivate(t, PendingPath(root), string(make([]byte, 65537))) },
		"public": func(t *testing.T) {
			if err := os.Chmod(PendingPath(root), 0644); err != nil {
				t.Fatal(err)
			}
		},
		"linked": func(t *testing.T) {
			if err := os.Link(PendingPath(root), filepath.Join(parent, "second")); err != nil {
				t.Fatal(err)
			}
		},
		"symlink": func(t *testing.T) {
			writePrivate(t, filepath.Join(parent, "target"), `{"intent":1}`)
			if err := os.Remove(PendingPath(root)); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("target", PendingPath(root)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, p := range []string{PendingPath(root), filepath.Join(parent, "second"), filepath.Join(parent, "target")} {
				if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			}
			writePrivate(t, PendingPath(root), `{"intent":1}`)
			fault(t)
			if _, err := PendingFile(root); err != handoff.Refused {
				t.Fatal(err)
			}
		})
	}
}

func TestSameStatComparesTheStableIdentity(t *testing.T) {
	var a unix.Stat_t
	if err := unix.Lstat(t.TempDir(), &a); err != nil {
		t.Fatal(err)
	}
	if !SameStat(a, a) {
		t.Fatal("a stat differs from itself")
	}
	b := a
	b.Atim.Sec++
	if !SameStat(a, b) {
		t.Fatal("access time is not identity")
	}
	for name, change := range map[string]func(*unix.Stat_t){
		"device": func(s *unix.Stat_t) { s.Dev++ },
		"inode":  func(s *unix.Stat_t) { s.Ino++ },
		"mode":   func(s *unix.Stat_t) { s.Mode++ },
		"owner":  func(s *unix.Stat_t) { s.Uid++ },
		"group":  func(s *unix.Stat_t) { s.Gid++ },
		"links":  func(s *unix.Stat_t) { s.Nlink++ },
		"size":   func(s *unix.Stat_t) { s.Size++ },
		"mtime":  func(s *unix.Stat_t) { s.Mtim.Nsec++ },
		"ctime":  func(s *unix.Stat_t) { s.Ctim.Nsec++ },
	} {
		b := a
		change(&b)
		if SameStat(a, b) {
			t.Errorf("%s change is invisible", name)
		}
	}
}

func bindingOf(t *testing.T, path string) profile.Binding {
	t.Helper()
	r := statRoot(t, path)
	return profile.Binding{ProfileID: "p1", Root: r.Path, Device: r.Device, Inode: r.Inode}
}

func TestParentAndRefusePendingRequireThePrivateRoot(t *testing.T) {
	root := recoveryRoot(t, "", "go-core")
	binding := bindingOf(t, root.Path)
	fd, err := Parent(binding)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Close(fd); err != nil {
		t.Fatal(err)
	}
	if err := RefusePending(binding); err != nil {
		t.Fatal("absent intent refused", err)
	}
	writePrivate(t, PendingPath(root.Path), "{}")
	if err := RefusePending(binding); err != handoff.Refused {
		t.Fatal("pending intent accepted", err)
	}
	other := binding
	other.Inode++
	if fd, err := Parent(other); err != handoff.Refused || fd != -1 {
		t.Fatal(fd, err)
	}
	if err := RefusePending(other); err != handoff.Refused {
		t.Fatal(err)
	}
	public := recoveryRoot(t, "", "public")
	if err := os.Chmod(public.Path, 0755); err != nil {
		t.Fatal(err)
	}
	if fd, err := Parent(bindingOf(t, public.Path)); err != handoff.Refused || fd != -1 {
		t.Fatal(fd, err)
	}
	if fd, err := Parent(profile.Binding{Root: filepath.Join(root.Path, "absent")}); err != handoff.Refused || fd != -1 {
		t.Fatal(fd, err)
	}
}

// qualifiedProfile is a disposable selected root with its three private
// children, qualified the way Verify requalifies it.
func qualifiedProfile(t *testing.T) (profile.Binding, profile.Root, profile.Root, profile.Root) {
	t.Helper()
	root := recoveryRoot(t, "", "selected")
	for _, child := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root.Path, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	binding := bindingOf(t, root.Path)
	q, err := profile.Qualify(binding)
	var failure *profile.Failure
	if errors.As(err, &failure) && failure.Code == profile.Refused {
		t.Skipf("temporary directory ancestors are not qualifiable here: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	computer, chat, err := q.Roots()
	if err != nil {
		t.Fatal(err)
	}
	task, err := q.TaskRoot()
	if err != nil {
		t.Fatal(err)
	}
	return binding, computer, chat, task
}

func TestVerifyRequiresTheExactPreservedEvidence(t *testing.T) {
	build := func(t *testing.T) (profile.Binding, profile.Root, profile.Root, *Preservation) {
		binding, computer, chat, task := qualifiedProfile(t)
		archive := emptyChat(t)
		files, err := ArchiveFiles(context.Background(), archive)
		if err != nil {
			t.Fatal(err)
		}
		writePrivate(t, PendingPath(binding.Root), `{"intent":1}`)
		intent, err := PendingFile(binding.Root)
		if err != nil {
			t.Fatal(err)
		}
		return binding, computer, task, &Preservation{Archive: archive, NewChat: chat, Files: files, PendingDigest: intent.SHA256, PendingIdentity: intent}
	}
	binding, computer, task, p := build(t)
	if err := Verify(context.Background(), binding, computer, task, p); err != nil {
		t.Fatal("exact evidence refused", err)
	}
	if err := Verify(context.Background(), binding, computer, task, nil); err != handoff.Refused {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Verify(cancelled, binding, computer, task, p); err != handoff.Refused {
		t.Fatal(err)
	}
	invalid := binding
	invalid.ProfileID = ""
	var failure *profile.Failure
	if err := Verify(context.Background(), invalid, computer, task, p); !errors.As(err, &failure) || failure.Code != profile.Invalid {
		t.Fatal("qualification failure is not passed through", err)
	}
	for name, fault := range map[string]func(*testing.T, profile.Binding, *profile.Root, *profile.Root, *Preservation){
		"other computer": func(t *testing.T, _ profile.Binding, c, _ *profile.Root, _ *Preservation) { c.Inode++ },
		"other task":     func(t *testing.T, _ profile.Binding, _, k *profile.Root, _ *Preservation) { k.Inode++ },
		"other chat":     func(t *testing.T, _ profile.Binding, _, _ *profile.Root, p *Preservation) { p.NewChat.Inode++ },
		"archive changed": func(t *testing.T, _ profile.Binding, _, _ *profile.Root, p *Preservation) {
			writePrivate(t, filepath.Join(p.Archive.Path, "chat-lifecycle.json"), "[]")
		},
		"archive inventory": func(t *testing.T, _ profile.Binding, _, _ *profile.Root, p *Preservation) {
			delete(p.Files, "chat-results/record")
		},
		"intent changed": func(t *testing.T, b profile.Binding, _, _ *profile.Root, _ *Preservation) {
			writePrivate(t, PendingPath(b.Root), `{"intent":2}`)
		},
		"intent removed": func(t *testing.T, b profile.Binding, _, _ *profile.Root, _ *Preservation) {
			if err := os.Remove(PendingPath(b.Root)); err != nil {
				t.Fatal(err)
			}
		},
		"digest": func(t *testing.T, _ profile.Binding, _, _ *profile.Root, p *Preservation) { p.PendingDigest[0]++ },
	} {
		t.Run(name, func(t *testing.T) {
			binding, computer, task, p := build(t)
			fault(t, binding, &computer, &task, p)
			// The qualification's close joins the failure, as it always did.
			if err := Verify(context.Background(), binding, computer, task, p); !errors.Is(err, handoff.Unknown) || err.Error() != string(handoff.Unknown) {
				t.Fatalf("Verify = %v, want %v", err, handoff.Unknown)
			}
		})
	}
}
