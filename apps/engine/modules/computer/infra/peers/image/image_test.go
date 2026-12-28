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

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	imagesvc "github.com/legrch/farol/apps/engine/modules/release/app/services/image"
	imagect "github.com/legrch/farol/apps/engine/modules/release/inbound/peers/image"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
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
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/installed-image-tree.json")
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
	return capability.Image{Directory: app + code, Executable: filepath.Join(app, "Contents", "MacOS", "Sample"), Digest: table.Digest, Program: programOf(t, app)}
}

// programOf is one of the fixture's files below the code of app.
func programOf(t *testing.T, app string) string {
	t.Helper()
	var found string
	must(t, filepath.WalkDir(app+code, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			found = path
		}
		return err
	}))
	if found == "" {
		t.Fatal("the fixture has no file below its code")
	}
	return found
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
		"no program":                     func(i *capability.Image) { i.Program = "" },
		"a program outside the copy":     func(i *capability.Image) { i.Program = "/bin/sh" },
		"a program beside the code":      func(i *capability.Image) { i.Program = i.Executable },
		"a program that is not there":    func(i *capability.Image) { i.Program = i.Directory + "/none" },
		"an unclean path": func(i *capability.Image) {
			i.Executable = app(told) + "/Contents/../Contents/MacOS/Sample"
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
