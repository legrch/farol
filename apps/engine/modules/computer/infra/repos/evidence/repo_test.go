//go:build darwin || linux

package evidence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

const (
	old    = "the old file\n"
	report = "the report\n"
)

// yes lets the file be put in place.
func yes() bool { return true }

func folder(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func content(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func names(t *testing.T, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, entry := range entries {
		out = append(out, entry.Name())
	}
	return out
}

// refused checks the class and code of a failure, and that it names no path.
func refused(t *testing.T, err error, kind failure.Kind, code, root string) {
	t.Helper()
	var coded *failure.Error
	if !errors.As(err, &coded) || coded.Kind() != kind || coded.Code() != code || strings.Contains(err.Error(), root) {
		t.Fatal(kind, code, err)
	}
}

func TestReplaceWritesAPrivateFile(t *testing.T) {
	for name, existing := range map[string]bool{
		"absent":   false,
		"own file": true,
	} {
		t.Run(name, func(t *testing.T) {
			root := folder(t)
			target := filepath.Join(root, "support.json")
			if existing {
				put(t, target, old)
			}
			mask := unix.Umask(0o277)
			defer unix.Umask(mask)
			written, err := Repo{}.ReplaceFile(context.Background(), repoport.ReplaceFileParams{
				Target:  target,
				Content: []byte(report),
				Publish: yes,
			})
			if err != nil || written != "support.json" || content(t, target) != report {
				t.Fatal(written, err)
			}
			info, err := os.Lstat(target)
			if err != nil || info.Mode() != 0o600 || !slices.Equal(names(t, root), []string{"support.json"}) {
				t.Fatal(info.Mode(), err, names(t, root))
			}
		})
	}
}

// A folder reached through a link is the folder the link names.
func TestReplaceResolvesTheFolder(t *testing.T) {
	root := folder(t)
	real := filepath.Join(root, "real", "inner")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	// ".." after a link is the parent of what the link names.
	if _, err := (Repo{}).ReplaceFile(context.Background(), repoport.ReplaceFileParams{
		Target:  root + "/alias/../support.json",
		Content: []byte(report),
		Publish: yes,
	}); err != nil {
		t.Fatal(err)
	}
	if content(t, filepath.Join(root, "real", "support.json")) != report {
		t.Fatal(names(t, root))
	}
}

func TestReplaceRefusesAnUnsafeTarget(t *testing.T) {
	for name, make := range map[string]func(t *testing.T, root, target string){
		"symbolic link": func(t *testing.T, root, target string) {
			put(t, filepath.Join(root, "other"), old)
			if err := os.Symlink(filepath.Join(root, "other"), target); err != nil {
				t.Fatal(err)
			}
		},
		"two names": func(t *testing.T, root, target string) {
			put(t, target, old)
			if err := os.Link(target, filepath.Join(root, "other")); err != nil {
				t.Fatal(err)
			}
		},
		"directory": func(t *testing.T, _, target string) {
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"pipe": func(t *testing.T, _, target string) {
			if err := unix.Mkfifo(target, 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := folder(t)
			target := filepath.Join(root, "support.json")
			make(t, root, target)
			before := names(t, root)
			mode, err := os.Lstat(target)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Repo{}.ReplaceFile(context.Background(), repoport.ReplaceFileParams{
				Target:  target,
				Content: []byte(report),
				Publish: yes,
			})
			refused(t, err, failure.Refused, codeUnsafe, root)
			after, err := os.Lstat(target)
			if err != nil || after.Mode() != mode.Mode() || !slices.Equal(names(t, root), before) {
				t.Fatal(after.Mode(), err, names(t, root))
			}
		})
	}
}

func TestReplaceRefusesABadTargetOrFolder(t *testing.T) {
	root := folder(t)
	put(t, filepath.Join(root, "file"), old)
	for _, target := range []string{"support.json", "", root + "/", root + "/.", root + "/..", root + "/a\x00b"} {
		_, err := Repo{}.ReplaceFile(context.Background(), repoport.ReplaceFileParams{
			Target:  target,
			Content: []byte(report),
			Publish: yes,
		})
		refused(t, err, failure.Refused, codeUnsafe, root)
	}
	for _, target := range []string{filepath.Join(root, "missing", "support.json"), filepath.Join(root, "file", "support.json")} {
		_, err := Repo{}.ReplaceFile(context.Background(), repoport.ReplaceFileParams{
			Target:  target,
			Content: []byte(report),
			Publish: yes,
		})
		refused(t, err, failure.Refused, codeFailed, root)
	}
}

// The folder of another user takes no report. Where the test runs as root
// there is none to try.
func TestReplaceRefusesAnotherUsersFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("every folder is root's own")
	}
	info, err := os.Stat("/usr")
	if err != nil || !info.IsDir() {
		t.Skip("no folder of another user")
	}
	_, err = Repo{}.ReplaceFile(context.Background(), repoport.ReplaceFileParams{
		Target:  "/usr/farol-support-test.json",
		Content: []byte(report),
		Publish: yes,
	})
	refused(t, err, failure.Refused, codeUnsafe, "/usr")
}

// Every step that can fail leaves no staged file. Before the rename the old
// target stays and the failure is refused; from the rename on it is unknown.
func TestReplaceFailsAtEachStep(t *testing.T) {
	for _, step := range []string{"open", "create", "mode", "write", "sync", "close", "publish", "rename", "settle"} {
		t.Run(step, func(t *testing.T) {
			root := folder(t)
			target := filepath.Join(root, "support.json")
			put(t, target, old)
			file := Repo{step: func(name string) error {
				// No sync at all: the full one and the ordinary one behind it.
				if name == step || step == "sync" && name == "fsync" {
					return errors.New(root)
				}
				return nil
			}}
			_, err := file.ReplaceFile(context.Background(), repoport.ReplaceFileParams{
				Target:  target,
				Content: []byte(report),
				Publish: yes,
			})
			kind, code, want := failure.Refused, codeFailed, old
			switch step {
			case "rename":
				kind, code = failure.Unknown, codeUnknown
			case "settle":
				kind, code, want = failure.Unknown, codeUnknown, report
			}
			refused(t, err, kind, code, root)
			// The injected rename failure is joined with a real rename, so the
			// report may already be there: that is why it is unknown.
			if step == "rename" {
				want = report
			}
			if content(t, target) != want || !slices.Equal(names(t, root), []string{"support.json"}) {
				t.Fatal(content(t, target), names(t, root))
			}
		})
	}
}

func TestReplaceStopsForACallerThatLeft(t *testing.T) {
	root := folder(t)
	target := filepath.Join(root, "support.json")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Repo{}.ReplaceFile(ended, repoport.ReplaceFileParams{
		Target:  target,
		Content: []byte(report),
		Publish: yes,
	})
	refused(t, err, failure.Refused, codeFailed, root)
	if len(names(t, root)) != 0 {
		t.Fatal(names(t, root))
	}
}

// What changes while the report is staged is seen before the rename: the path
// may no longer name the folder held, and the target may no longer be plain.
func TestReplaceRefusesAChangeUnderIt(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, chosen, target string){
		"folder swapped": func(t *testing.T, chosen, target string) {
			if err := errors.Join(os.Rename(chosen, chosen+".moved"), os.Mkdir(chosen, 0o700)); err != nil {
				t.Fatal(err)
			}
			put(t, target, old)
		},
		"folder became a link": func(t *testing.T, chosen, _ string) {
			if err := errors.Join(os.Rename(chosen, chosen+".moved"), os.Symlink(chosen+".moved", chosen)); err != nil {
				t.Fatal(err)
			}
		},
		"target became a link": func(t *testing.T, chosen, target string) {
			if err := errors.Join(os.Remove(target), os.Symlink(filepath.Join(chosen, "other"), target)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := folder(t)
			chosen := filepath.Join(root, "chosen")
			if err := os.Mkdir(chosen, 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(chosen, "support.json")
			put(t, target, old)
			file := Repo{step: func(at string) error {
				if at == "publish" {
					change(t, chosen, target)
				}
				return nil
			}}
			_, err := file.ReplaceFile(context.Background(), repoport.ReplaceFileParams{
				Target:  target,
				Content: []byte(report),
				Publish: yes,
			})
			refused(t, err, failure.Refused, codeUnsafe, root)
			for _, directory := range []string{chosen, chosen + ".moved"} {
				entries, err := os.ReadDir(directory)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				for _, entry := range entries {
					if entry.Name() != "support.json" {
						t.Fatal("left behind", entry.Name())
					}
					if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && content(t, filepath.Join(directory, entry.Name())) != old {
						t.Fatal("the old file changed")
					}
				}
			}
		})
	}
}

// The decision is asked once, after every check and with the staged file
// ready. A refused one leaves the old target and nothing staged.
func TestReplaceAsksBeforeItPutsTheFileInPlace(t *testing.T) {
	for name, may := range map[string]bool{
		"yes": true,
		"no":  false,
	} {
		t.Run(name, func(t *testing.T) {
			root := folder(t)
			target := filepath.Join(root, "support.json")
			put(t, target, old)
			asked := 0
			_, err := Repo{}.ReplaceFile(context.Background(), repoport.ReplaceFileParams{
				Target:  target,
				Content: []byte(report),
				Publish: func() bool {
					asked++
					if content(t, target) != old || len(names(t, root)) != 2 {
						t.Fatal("asked too early or too late", names(t, root))
					}
					return may
				},
			})
			want := report
			if !may {
				want = old
				refused(t, err, failure.Refused, codeFailed, root)
			} else if err != nil {
				t.Fatal(err)
			}
			if asked != 1 || content(t, target) != want || !slices.Equal(names(t, root), []string{"support.json"}) {
				t.Fatal(asked, content(t, target), names(t, root))
			}
		})
	}
}

// A call that returns after the caller left is followed by nothing but the
// removal of what was staged.
func TestReplaceRemovesTheStagedFileWhenAStalledStepReturns(t *testing.T) {
	for _, stalled := range []string{"mode", "write", "sync", "close", "publish"} {
		t.Run(stalled, func(t *testing.T) {
			root := folder(t)
			target := filepath.Join(root, "support.json")
			put(t, target, old)
			left, cancel := context.WithCancel(context.Background())
			defer cancel()
			after := []string{}
			file := Repo{step: func(name string) error {
				if len(after) != 0 || name == stalled {
					after = append(after, name)
				}
				if name == stalled {
					cancel()
				}
				return nil
			}}
			_, err := file.ReplaceFile(left, repoport.ReplaceFileParams{
				Target:  target,
				Content: []byte(report),
				Publish: func() bool {
					t.Fatal("asked after the caller left")
					return false
				},
			})
			refused(t, err, failure.Refused, codeFailed, root)
			if content(t, target) != old || !slices.Equal(names(t, root), []string{"support.json"}) ||
				slices.Contains(after, "rename") {
				t.Fatal(after, content(t, target), names(t, root))
			}
		})
	}
}

// Where the full sync of macOS is refused, an ordinary fsync is taken for it,
// and only when that fails too is the report not durable. Elsewhere a failed
// sync is not asked again.
func TestReplaceFallsBackToAnOrdinarySync(t *testing.T) {
	for name, c := range map[string]struct {
		system string
		fails  func(asked []string) bool
		asked  []string
		kind   failure.Kind
		code   string
		want   string
	}{
		"the full sync is refused": {"darwin", func(asked []string) bool { return asked[len(asked)-1] == "sync" },
			[]string{"sync", "fsync", "sync", "fsync"}, 0, "", report},
		"neither syncs the file": {"darwin", func([]string) bool { return true },
			[]string{"sync", "fsync"}, failure.Refused, codeFailed, old},
		"neither syncs the folder": {"darwin", func(asked []string) bool { return len(asked) > 1 },
			[]string{"sync", "sync", "fsync"}, failure.Unknown, codeUnknown, report},
		"another system": {"linux", func([]string) bool { return true },
			[]string{"sync"}, failure.Refused, codeFailed, old},
	} {
		t.Run(name, func(t *testing.T) {
			root := folder(t)
			target := filepath.Join(root, "support.json")
			put(t, target, old)
			asked := []string{}
			file := Repo{
				system: c.system,
				step: func(step string) error {
					if step != "sync" && step != "fsync" {
						return nil
					}
					asked = append(asked, step)
					if c.fails(asked) {
						return errors.New("not supported")
					}
					return nil
				},
			}
			_, err := file.ReplaceFile(context.Background(), repoport.ReplaceFileParams{
				Target:  target,
				Content: []byte(report),
				Publish: yes,
			})
			if c.code == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				refused(t, err, c.kind, c.code, root)
			}
			if !slices.Equal(asked, c.asked) || content(t, target) != c.want || !slices.Equal(names(t, root), []string{"support.json"}) {
				t.Fatal(asked, content(t, target), names(t, root))
			}
		})
	}
}
