//go:build darwin || linux

package sweep

import (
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
	if kept := h.start(running); len(kept) != 0 || h.asked != 0 {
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
	h.note(h.at("download-x", "previous.app"))
	// A name alone allows nothing. No released version wrote one.
	h.note(h.at(one, ".spent-previous.app"))
	h.note(h.at(sweep.Captures, sweep.Prefix+strings.Repeat("e", 32)))
	kept := h.start(running)
	if got := len(h.notes()); got != 8 {
		t.Error(got, h.notes())
	}
	for _, name := range []string{one + "/.spent-previous.app", sweep.Captures + "/" + sweep.Prefix} {
		if !said(kept, name, errNoIntent) {
			t.Error(name, kept)
		}
	}
	if !said(kept, one+"/previous.app", errForeign) {
		t.Error(kept)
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

// A capture that does not say what it was built as is asked about by its digest.
func TestACaptureWithoutABuildAsksForTheDigest(t *testing.T) {
	h := newHome(t)
	h.check(os.Remove(h.at(sweep.Captures, running, identity)))
	if kept := h.start(running); len(kept) != 0 || h.asked != 0 {
		t.Error(kept, h.asked)
	}
	h.wantImages()
}
