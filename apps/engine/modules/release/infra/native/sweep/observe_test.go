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
	// Nothing beside it, but not the application.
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
		one + "/previous.app": errForeign, sweep.Captures + "/" + earlier: errBeside, sweep.Captures + "/" + lone: errContent,
		two + "/previous.app": errContent, two + "/staged.app": errContent,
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

// What the build says is never a reason to remove anything: without it the running
// build is measured.
func TestTheRunningCaptureStaysWhateverItSays(t *testing.T) {
	for name, text := range map[string]string{"torn": `{"product":`, "another build": `{"product":"Farol","buildId":"old"}`} {
		h := newHome(t)
		h.write(filepath.Join(sweep.Root, sweep.Captures, running, application, "Contents/Resources/app", identity), text)
		if kept := h.start(running); len(kept) != 0 {
			t.Error(name, kept)
		}
		h.wantImages()
	}
}

// A link at the name that an image had leads to the image: what names it means that one.
func TestALinkToARetiredImageStillNamesIt(t *testing.T) {
	h, image, _ := begun(t)
	h.check(os.Symlink(filepath.Base(image), h.at(one, "previous.app")))
	h.write("farol-state/config.json", `{"command":"`+h.at(one, "previous.app/Contents/executable")+`"}`)
	if kept := h.start(running); !said(kept, filepath.Base(image), errors.New("in use")) {
		t.Error(kept)
	}
	if _, err := os.Stat(filepath.Join(image, "Contents/executable")); err != nil {
		t.Error(err)
	}
	// Another application there is what the configuration means.
	h.check(os.Remove(h.at(one, "previous.app")))
	h.bundle(filepath.Join(one, "previous.app"), "old")
	h.start(running)
	h.wantImages(one + "/previous.app")
}
