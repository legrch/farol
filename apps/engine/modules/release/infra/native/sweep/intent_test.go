//go:build darwin || linux

package sweep

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
)

// begun is a profile in which a process died right after it renamed the image.
func begun(t *testing.T) (h *home, image, record string) {
	t.Helper()
	h = newHome(t)
	h.operation(one, "previous.app")
	h.system.unlink = func(int, string, int) error { return errDead }
	h.start(running)
	h.healthy()
	image = h.retired(one)
	return h, image, image + intentSuffix
}

func TestTheRecordSaysWhichObjectMayGo(t *testing.T) {
	h, image, record := begun(t)
	info, err := os.Lstat(record)
	h.check(err)
	if info.Mode() != 0o600 {
		t.Error(info.Mode())
	}
	r := h.hold()
	folder, parent, err := r.enter(r.folder, one)
	h.check(err)
	defer func() { _ = folder.Close() }()
	got, err := r.read(folder, filepath.Base(image))
	h.check(err)
	is, err := r.own(folder, filepath.Base(image), others)
	h.check(err)
	if want := intentOf(sweep.Image{Folder: one, Name: "previous.app", Retired: filepath.Base(image), Parent: parent, Is: is}); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
}

// Another number of the same disk is what a boot may give it.
func TestARecordSurvivesABoot(t *testing.T) {
	h, _, record := begun(t)
	data, err := os.ReadFile(record)
	h.check(err)
	device := `"device":"` + h.hold().is.Device + `"`
	if strings.Contains(string(data), `"birth":"0"`) || strings.Count(string(data), device) != 2 {
		t.Skip("this disk does not say when an entry was made")
	}
	h.check(os.WriteFile(record, []byte(strings.ReplaceAll(string(data), device, `"device":"77777"`)), 0o600))
	if kept := h.start(running); len(kept) != 0 {
		t.Error(kept)
	}
	h.wantImages()
}

func TestAnImageWithoutItsVeryRecordStays(t *testing.T) {
	for name, spoil := range map[string]func(h *home, image, record string){
		"no record":       func(h *home, _, record string) { h.check(os.Remove(record)) },
		"a torn record":   func(h *home, _, record string) { h.check(os.Truncate(record, 40)) },
		"an empty record": func(h *home, _, record string) { h.check(os.Truncate(record, 0)) },
		"an open record":  func(h *home, _, record string) { h.check(os.Chmod(record, 0o644)) },
		"a linked record": func(h *home, _, record string) {
			h.check(os.Rename(record, record+"~"))
			h.check(os.Symlink(record+"~", record))
		},
		"another object": func(h *home, image, _ string) { h.check(os.RemoveAll(image)); h.note(image) },
		"a link": func(h *home, image, _ string) {
			h.check(os.Rename(image, image+"~"))
			h.check(os.Symlink(image+"~", image))
		},
		"another folder's": func(h *home, image, record string) { h.replace(record, one, two) },
		"another name":     func(h *home, image, record string) { h.replace(record, "previous.app", "outside") },
		"another schema":   func(h *home, image, record string) { h.replace(record, "removal/1", "removal/2") },
		"another record":   func(h *home, image, record string) { h.replace(record, `"schema"`, `"more":1,"schema"`) },
	} {
		t.Run(name, func(t *testing.T) {
			h, image, record := begun(t)
			spoil(h, image, record)
			kept := h.start(running)
			if len(kept) == 0 {
				t.Error("nothing is said")
			}
			if _, err := os.Lstat(image); err != nil {
				t.Error("it is gone", err)
			}
			if name == "another object" && len(h.notes()) != 1 {
				t.Error("the note is gone")
			}
		})
	}
}

func (h *home) replace(file, from, to string) {
	h.Helper()
	data, err := os.ReadFile(file)
	h.check(err)
	h.check(os.WriteFile(file, []byte(strings.ReplaceAll(string(data), from, to)), 0o600))
}

// Everything it allowed is gone. What only has the name of a record is not Farol's.
func TestARecordWithoutARetiredImageGoes(t *testing.T) {
	for name, test := range map[string]struct {
		spoil func(h *home, record string)
		stays bool
	}{
		"its own":          {func(*home, string) {}, false},
		"a torn one":       {func(h *home, record string) { h.check(os.Truncate(record, 40)) }, true},
		"an empty one":     {func(h *home, record string) { h.check(os.Truncate(record, 0)) }, true},
		"another folder's": {func(h *home, record string) { h.replace(record, one, two) }, true},
		"another parent's": {func(h *home, record string) {
			is, _, _, err := New().system.entry(unix.AT_FDCWD, h.at(one))
			h.check(err)
			h.replace(record, `"inode":"`+is.Inode+`"`, `"inode":"1"`)
		}, true},
		"another name": {func(h *home, record string) { h.replace(record, "previous.app", "outside") }, true},
	} {
		t.Run(name, func(t *testing.T) {
			h, image, record := begun(t)
			h.check(os.RemoveAll(image))
			test.spoil(h, record)
			kept := h.start(running)
			if !test.stays {
				if len(kept) != 0 {
					t.Error(kept)
				}
				h.wantImages()
				return
			}
			if len(kept) != 1 || !said(kept, filepath.Base(record), errIntent) {
				t.Error(kept)
			}
			h.wantImages(one + "/" + filepath.Base(record))
		})
	}
}

// A record has its name only when all of it is on the disk.
func TestARecordThatWasCutShortHasNoName(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	real := h.system
	h.system.move = func(int, string, string) error { return errDead }
	h.system.unlink = func(int, string, int) error { return errDead }
	h.start(running)
	h.wantImages(one + "/previous.app")
	drafts, err := filepath.Glob(h.at(one, sweep.Prefix+"*"))
	if err != nil || len(drafts) != 1 || !strings.HasSuffix(drafts[0], intentSuffix+draft) {
		t.Fatal(drafts, err)
	}
	h.system = real
	if kept := h.start(running); !said(kept, filepath.Base(drafts[0]), errNoIntent) {
		t.Error(kept)
	}
	h.wantImages()
	if _, err := os.Stat(drafts[0]); err != nil {
		t.Error(err)
	}
}

func TestARecordThatCannotBeWrittenRenamesNothing(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	full := errors.New("no room")
	h.system.sync = func(*os.File) error { return full }
	if kept := h.start(running); !said(kept, "previous.app", full) {
		t.Error(kept)
	}
	h.wantImages(one + "/previous.app")
}
