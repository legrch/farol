//go:build darwin || linux

package sweep

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
)

func TestAnOperationThatIsNotOverKeepsItsImage(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	h.journal(one, "launch_requested")
	if kept := h.start(running); len(kept) != 1 || !said(kept, one+"/previous.app", errors.New("an update is not over")) || h.asked != 0 {
		t.Error(kept, h.asked)
	}
	h.wantImages(one + "/previous.app")
}

func TestAnUnreadableJournalKeepsTheImage(t *testing.T) {
	for name, spoil := range map[string]func(h *home, journal string){
		"missing":           func(h *home, journal string) { h.check(os.Remove(journal)) },
		"another schema":    func(h *home, journal string) { h.replace(journal, "journal/1", "journal/9") },
		"another operation": func(h *home, journal string) { h.replace(journal, one, two) },
		"open to others":    func(h *home, journal string) { h.check(os.Chmod(journal, 0o644)) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.operation(one, "previous.app")
			spoil(h, h.at(one, "journal.json"))
			if kept := h.start(running); !said(kept, one, errJournal) {
				t.Error(kept)
			}
			h.wantImages(one + "/previous.app")
		})
	}
}

func TestOnlyWhatTheUpdaterMakesIsAnImage(t *testing.T) {
	h := newHome(t)
	h.operation(one)
	outside := filepath.Join(h.profile, "outside")
	h.note(outside)
	h.check(os.Symlink(outside, h.at(one, "previous.app")))
	h.note(h.at(one, "Other.app"))
	h.note(h.at(sweep.Captures, "notes"))
	h.note(h.at(sweep.Captures, earlier, application))
	h.note(h.at(sweep.Captures, earlier, "beside"))
	// Nothing beside it, but not what an application has.
	lone := strings.Repeat("d", 64)
	h.note(h.at(sweep.Captures, lone, application))
	h.operation(two)
	h.note(h.at(two, "previous.app/Contents"))
	h.note(h.at(two, "staged.app/Contents"))
	h.note(h.at("download-x", "previous.app"))
	// A name alone allows nothing. No released version wrote one.
	h.note(h.at(one, ".spent-previous.app"))
	h.note(h.at(sweep.Captures, sweep.Prefix+strings.Repeat("e", 32)))
	kept := h.start(running)
	if got := len(h.notes()); got != 11 {
		t.Error(got, h.notes())
	}
	for _, name := range []string{one + "/.spent-previous.app", sweep.Captures + "/" + sweep.Prefix} {
		if !said(kept, name, errNoIntent) {
			t.Error(name, kept)
		}
	}
	for name, why := range map[string]error{
		one + "/previous.app": errForeign, sweep.Captures + "/" + earlier: errContents, sweep.Captures + "/" + lone: errContents,
		two + "/previous.app": errLayout, two + "/staged.app": errLayout,
	} {
		if !said(kept, name, why) {
			t.Error(name, kept)
		}
	}
}

func TestAFolderOpenToOthersIsNotTheUpdaters(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	h.check(os.Chmod(h.at(one), 0o755))
	if kept := h.start(running); !said(kept, one, errForeign) {
		t.Error(kept)
	}
	h.wantImages(one + "/previous.app")
}

// A capture has to say which build of Farol it is.
func TestACaptureThatDoesNotSayItsBuildStays(t *testing.T) {
	file := filepath.Join(sweep.Root, sweep.Captures, earlier, application, contents, "Resources/app", identity)
	for name, spoil := range map[string]func(*home){
		"nothing":         func(h *home) { h.check(os.Remove(filepath.Join(h.profile, file))) },
		"torn":            func(h *home) { h.write(file, `{"product":"Farol"`) },
		"no build":        func(h *home) { h.write(file, `{"product":"Farol"}`) },
		"another product": func(h *home) { h.write(file, `{"product":"Other","buildId":"old"}`) },
		"no plist": func(h *home) {
			h.check(os.Remove(h.at(sweep.Captures, earlier, application, contents, "Info.plist")))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.capture(earlier, "old")
			spoil(h)
			why := errIdentity
			if name == "no plist" {
				why = errLayout
			}
			if kept := h.start(running); len(kept) != 1 || !said(kept, earlier, why) || h.asked != 0 {
				t.Error(kept, h.asked)
			}
			h.wantImages(sweep.Captures + "/" + earlier)
		})
	}
}

// The copy is made entry by entry in no known order, so one that was stopped has any
// part of an application. Only staged.app is one.
func TestACopyThatWasStoppedGoes(t *testing.T) {
	for name, part := range map[string]string{"nothing yet": "", "no contents": contents, "a part": contents + "/MacOS/Farol", "another part": contents + "/Resources/app"} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			h.operation(one)
			for _, bundle := range []string{"staged.app", "previous.app"} {
				h.check(os.MkdirAll(h.at(one, bundle, part), 0o700))
			}
			if kept := h.start(running); len(kept) != 1 || !said(kept, one+"/previous.app", errLayout) {
				t.Error(kept)
			}
			h.wantImages(one + "/previous.app")
		})
	}
}

// The Finder writes it into every folder that somebody opens.
func TestTheFileOfTheFinderGoesWithTheImage(t *testing.T) {
	places := []string{filepath.Join(one, "previous.app"), filepath.Join(sweep.Captures, earlier), filepath.Join(sweep.Captures, earlier, application)}
	for _, folder := range []bool{false, true} {
		h := newHome(t)
		h.operation(one, "previous.app")
		h.capture(earlier, "old")
		for _, at := range places {
			if folder {
				h.note(h.at(at, finder))
			} else {
				h.write(filepath.Join(sweep.Root, at, finder), "x")
			}
		}
		kept := h.start(running)
		if folder {
			if len(kept) != 2 || len(h.notes()) != 3 {
				t.Error(kept, h.notes())
			}
			continue
		}
		if len(kept) != 0 {
			t.Error(kept)
		}
		h.wantImages()
	}
}
