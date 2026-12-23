package image

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	imagesvc "github.com/legrch/farol/modules/release/app/services/image"
	imagect "github.com/legrch/farol/modules/release/contracts/image"
	"github.com/legrch/farol/modules/release/infra/native/tree"
	"golang.org/x/sys/unix"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// fixture is the tree whose digest the desktop's own code recorded.
type fixture struct {
	Digest  string
	Entries []struct {
		Path, Mode string
		Text, Link *string
	}
}

func recorded(t *testing.T) fixture {
	t.Helper()
	raw, err := os.ReadFile("../../../../../tests/fixtures/installed-image-tree.json")
	must(t, err)
	var table fixture
	must(t, json.Unmarshal(raw, &table))
	if len(table.Entries) == 0 || table.Digest == "" {
		t.Fatal("the fixture is empty")
	}
	return table
}

func dir(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	must(t, os.Mkdir(path, mode))
	must(t, os.Chmod(path, mode))
}

// captured lays the fixture out as the desktop's capture publishes a copy and
// answers what the desktop would tell of it.
func captured(t *testing.T) capability.Image {
	t.Helper()
	table := recorded(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	installed := filepath.Join(base, "installed-updates")
	root := filepath.Join(installed, captures)
	capture := filepath.Join(root, table.Digest)
	app := filepath.Join(capture, bundle)
	for _, path := range []string{installed, root, capture, app} {
		dir(t, path, 0o700)
	}
	for _, entry := range table.Entries {
		path := filepath.Join(app, entry.Path)
		if entry.Link != nil {
			must(t, os.Symlink(*entry.Link, path))
			// A link's mode follows the umask on macOS and is 777 on Linux.
			if runtime.GOOS == "darwin" {
				must(t, unix.Fchmodat(unix.AT_FDCWD, path, 0o777, unix.AT_SYMLINK_NOFOLLOW))
			}
			continue
		}
		mode, err := strconv.ParseUint(entry.Mode, 8, 32)
		must(t, err)
		if entry.Text == nil {
			must(t, os.Mkdir(path, 0o700))
		} else {
			must(t, os.WriteFile(path, []byte(*entry.Text), 0o600))
		}
		must(t, os.Chmod(path, os.FileMode(mode)))
	}
	return capability.Image{Directory: app + code, Executable: filepath.Join(app, "Contents", "MacOS", "Farol"), Digest: table.Digest}
}

// release is Release's real verification over its real measure.
func release() *imagect.Contract {
	return imagect.New(imagesvc.New(tree.Measurer{}))
}

func unconfirmed(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrUnconfirmed) {
		t.Fatal("the copy passed: ", err)
	}
}

// The digest that Release reads is the one the desktop's code recorded over the
// same links, modes, empty directories and names.
func TestTheCapturedCopyPassesWithTheDigestTheDesktopRecorded(t *testing.T) {
	told := captured(t)
	owner := New(release())
	for range 2 {
		must(t, owner.Recheck(context.Background(), told))
	}
}

func app(told capability.Image) string {
	found, _ := place(told)
	return found
}

func TestWhatIsNotKnownRefuses(t *testing.T) {
	told := captured(t)
	for name, change := range map[string]func(*capability.Image){
		"no digest":     func(i *capability.Image) { i.Digest = "" },
		"another":       func(i *capability.Image) { i.Digest = i.Digest[1:] + "0" },
		"no directory":  func(i *capability.Image) { i.Directory = "" },
		"no executable": func(i *capability.Image) { i.Executable = "" },
		"code elsewhere": func(i *capability.Image) {
			i.Directory = app(told) + "/Contents/Resources"
		},
		"an executable outside the copy": func(i *capability.Image) { i.Executable = "/bin/sh" },
		"an unclean path": func(i *capability.Image) {
			i.Executable = app(told) + "/Contents/../Contents/MacOS/Farol"
		},
		"a slot that is no capture": func(i *capability.Image) {
			i.Directory, i.Executable = "/Applications/Farol.app"+code, "/Applications/Farol.app/Contents/MacOS/Farol"
		},
	} {
		t.Run(name, func(t *testing.T) {
			asked := told
			change(&asked)
			unconfirmed(t, New(release()).Recheck(context.Background(), asked))
		})
	}
	unconfirmed(t, New(nil).Recheck(context.Background(), told))
	unconfirmed(t, (*Copy)(nil).Recheck(context.Background(), told))
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	unconfirmed(t, New(release()).Recheck(ended, told))
}

// Each change is seen by a copy that passed before it: nothing is remembered
// over a later use.
func TestAChangedCopyIsSeenAtTheNextUse(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, app string){
		"a byte": func(t *testing.T, app string) {
			must(t, os.WriteFile(filepath.Join(app, "Contents/Resources/app/computer-mcp.cjs"), []byte("// another\n"), 0o644))
		},
		"a mode": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Join(app, "Contents/Resources/nothing"), 0o640))
		},
		"an entry": func(t *testing.T, app string) { dir(t, filepath.Join(app, "Contents/Resources/added"), 0o700) },
		"a link": func(t *testing.T, app string) {
			link := filepath.Join(app, "Contents/Resources/current")
			must(t, os.Remove(link))
			must(t, os.Symlink("shared", link))
		},
		"a link out of the copy": func(t *testing.T, app string) {
			must(t, os.Symlink("../../../..", filepath.Join(app, "Contents/out")))
		},
		"an app others can enter": func(t *testing.T, app string) { must(t, os.Chmod(app, 0o755)) },
		"a capture others can enter": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Dir(app), 0o750))
		},
		"captures others can enter": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Dir(filepath.Dir(app)), 0o701))
		},
		"a parent others can write": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Dir(filepath.Dir(filepath.Dir(app))), 0o720))
		},
		"an ancestor others can write": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(app)))), 0o777))
		},
		"an executable with a second name": func(t *testing.T, app string) {
			must(t, os.Link(filepath.Join(app, "Contents/MacOS/Farol"), filepath.Join(filepath.Dir(app), "second")))
		},
		"an executable others can write": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Join(app, "Contents/MacOS/Farol"), 0o775))
		},
		"a file that cannot be run": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Join(app, "Contents/MacOS/Farol"), 0o644))
		},
		"the same bytes in another executable": func(t *testing.T, app string) {
			path := filepath.Join(app, "Contents/MacOS/Farol")
			raw, err := os.ReadFile(path)
			must(t, err)
			must(t, os.Rename(path, filepath.Join(filepath.Dir(app), "old")))
			must(t, os.WriteFile(path, raw, 0o700))
			must(t, os.Chmod(path, 0o755))
		},
		"an app reached through a link": func(t *testing.T, app string) {
			moved := filepath.Join(filepath.Dir(app), "moved")
			must(t, os.Rename(app, moved))
			must(t, os.Symlink(moved, app))
		},
	} {
		t.Run(name, func(t *testing.T) {
			told := captured(t)
			owner := New(release())
			must(t, owner.Recheck(context.Background(), told))
			change(t, app(told))
			unconfirmed(t, owner.Recheck(context.Background(), told))
		})
	}
}

// The process has one copy: a second one, though whole, is refused.
func TestAnotherCopyIsRefusedAfterTheFirstPassed(t *testing.T) {
	first, second := captured(t), captured(t)
	owner := New(release())
	must(t, owner.Recheck(context.Background(), first))
	unconfirmed(t, owner.Recheck(context.Background(), second))
	must(t, owner.Recheck(context.Background(), first))
}

// reading stands in for Release where what happens during the read matters.
type reading func(context.Context) error

func (r reading) Verify(ctx context.Context, _ imagect.VerifyRequest) (*imagect.VerifyResponse, error) {
	return &imagect.VerifyResponse{}, r(ctx)
}

func TestACopySwappedOrACallerGoneDuringTheReadRefuses(t *testing.T) {
	told := captured(t)
	swapped := &Copy{release: reading(func(context.Context) error {
		return os.Chmod(app(told), 0o500)
	})}
	unconfirmed(t, swapped.Recheck(context.Background(), told))
	must(t, os.Chmod(app(told), 0o700))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gone := &Copy{release: reading(func(context.Context) error { cancel(); return nil })}
	unconfirmed(t, gone.Recheck(ctx, told))
}
