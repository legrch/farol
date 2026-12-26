//go:build darwin || linux

package sweep

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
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
	parent, err := r.own(r.folder, one, all)
	h.check(err)
	h.check(r.parent(sweep.Image{Folder: one, Parent: parent}, func(at *level) error {
		got, err := r.read(at, filepath.Base(image))
		h.check(err)
		is, err := r.own(at.folder, filepath.Base(image), others)
		h.check(err)
		list := inventory{}
		h.check(filepath.WalkDir(image, func(path string, _ fs.DirEntry, err error) error {
			if err != nil || path == image {
				return err
			}
			is, mode, _, err := r.system.entry(unix.AT_FDCWD, path)
			list[strings.TrimPrefix(path, image+"/")] = itemOf(mode, is)
			return err
		}))
		want := intentOf(sweep.Image{Folder: one, Name: "previous.app", Retired: filepath.Base(image), Parent: parent, Is: is}, list)
		if !reflect.DeepEqual(got.intent, want) || len(list) != entries {
			t.Errorf("%+v, want %+v", got.intent, want)
		}
		return nil
	}))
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

// exchange puts a private note of the owner's in the place of a file.
func (h *home) exchange(file string) {
	h.Helper()
	h.check(os.WriteFile(file+"~", []byte(note), 0o600))
	h.check(os.Rename(file+"~", file))
}

func (h *home) wantNote(file string) {
	h.Helper()
	if data, err := os.ReadFile(file); err != nil || string(data) != note {
		h.Error("the note is gone", err)
	}
}

// What has the name of the draft by then is not the draft.
func TestWhatTakesThePlaceOfADraftStays(t *testing.T) {
	for name, fails := range map[string]bool{"the publication fails": true, "it is published": false} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.operation(one, "previous.app")
			real, at := h.system, ""
			h.system.move = func(dir int, from, to string) error {
				if !strings.HasSuffix(from, draft) {
					return real.move(dir, from, to)
				}
				at = h.at(one, from)
				h.exchange(at)
				if fails {
					return errDead
				}
				at = h.at(one, to)
				return real.move(dir, from, to)
			}
			if kept := h.start(running); len(kept) != 1 || !strings.Contains(kept[0], one+"/previous.app: ") {
				t.Error(kept)
			}
			h.wantNote(at)
			if _, err := os.Stat(h.at(one, "previous.app/Contents/executable")); err != nil {
				t.Error("the image was renamed", err)
			}
		})
	}
}

// And before it is published at all.
func TestADraftThatIsExchangedWhileItIsWrittenIsNotPublished(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	real, at := h.system, ""
	h.system.sync = func(file *os.File) error {
		if at == "" {
			at = h.at(one, file.Name())
			h.exchange(at)
		}
		return real.sync(file)
	}
	if kept := h.start(running); !said(kept, one+"/previous.app", errChanged) {
		t.Error(kept)
	}
	h.wantNote(at)
	h.wantImages(one + "/previous.app")
}

func TestWhatTakesThePlaceOfARecordStays(t *testing.T) {
	t.Run("in the removal", func(t *testing.T) {
		h := newHome(t)
		h.operation(one, "previous.app")
		real, record := h.system, ""
		h.system.unlink = func(dir int, name string, flags int) error {
			if record == "" {
				record = h.retired(one) + intentSuffix
				h.exchange(record)
			}
			return real.unlink(dir, name, flags)
		}
		if kept := h.start(running); !said(kept, one, errRecord) {
			t.Error(kept)
		}
		h.wantNote(record)
		h.system = real
		if kept := h.start(running); !said(kept, filepath.Base(record), errIntent) {
			t.Error(kept)
		}
		h.wantNote(record)
	})
	t.Run("before the name is given back", func(t *testing.T) {
		h := newHome(t)
		h.operation(one, "previous.app")
		r := h.hold()
		retired := h.retire(r)
		record := h.at(one, retired.Retired+intentSuffix)
		h.exchange(record)
		if err := r.Restore(retired); !errors.Is(err, errRecord) {
			t.Error(err)
		}
		h.wantNote(record)
	})
	t.Run("with the same bytes", func(t *testing.T) {
		h := newHome(t)
		h.operation(one, "previous.app")
		r := h.hold()
		retired := h.retire(r)
		record := h.at(one, retired.Retired+intentSuffix)
		data, err := os.ReadFile(record)
		h.check(err)
		h.check(os.Rename(record, h.at(one, "aside")))
		h.check(os.WriteFile(record, data, 0o600))
		if err := r.Remove(t.Context(), retired); !errors.Is(err, errRecord) {
			t.Error(err)
		}
		if _, err := os.Stat(h.at(one, retired.Retired, "Contents/executable")); err != nil {
			t.Error(err)
		}
	})
}
