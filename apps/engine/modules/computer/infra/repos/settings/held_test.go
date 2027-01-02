package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
)

func TestTheMarkIsOnePrivateFileBesideTheSettings(t *testing.T) {
	root, file, first := folder(t)
	mark := file.Held()
	if held := mark.ReadHeld(); !held.None() {
		t.Fatal("held without a mark", held)
	}
	taken := reduction.Reduction{
		Before:  first,
		Lowered: first.With("computer.name", "Desk"),
	}
	if err := mark.SaveHeld(reduction.HeldAccess{
		Reductions: []reduction.Reduction{taken},
		Unknown:    true,
	}); err != nil {
		t.Fatal(err)
	}
	// The writer that is lost still says what it could not save.
	file.FenceDocument()
	if err := mark.SaveHeld(reduction.HeldAccess{Reductions: []reduction.Reduction{taken}}); err != nil {
		t.Fatal(err)
	}
	held := mark.ReadHeld()
	if held.Unknown || len(held.Reductions) != 1 || !document.Same(held.Reductions[0].Before, first) || !document.Same(held.Reductions[0].Lowered, taken.Lowered) {
		t.Fatal(held)
	}
	raw, err := os.ReadFile(filepath.Join(root, "resume-held"))
	if err != nil || string(raw) != `{"version":1,"unknown":false,"reductions":[{"before":`+string(document.Compact(first))+`,"lowered":`+string(document.Compact(taken.Lowered))+"}]}\n" {
		t.Fatal(string(raw), err)
	}
	info, err := os.Stat(filepath.Join(root, "resume-held"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info, err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 1 {
		t.Fatal("a sibling was left behind")
	}
	// One that could not be removed says that nothing is held.
	if err := mark.SaveHeld(reduction.HeldAccess{}); err != nil {
		t.Fatal(err)
	}
	if raw, err = os.ReadFile(filepath.Join(root, "resume-held")); err != nil || string(raw) != `{"version":1,"unknown":false,"reductions":[]}`+"\n" || !mark.ReadHeld().None() {
		t.Fatal(string(raw), err)
	}
	for range 2 {
		if err := mark.DeleteHeld(); err != nil {
			t.Fatal(err)
		}
	}
	if held := mark.ReadHeld(); !held.None() {
		t.Fatal(held)
	}
}

// What cannot be read as this version writes it says that something is held.
func TestAMarkThatIsNotReadIsUnknown(t *testing.T) {
	root, file, first := folder(t)
	mark, path := file.Held(), filepath.Join(root, "resume-held")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	whole := string(heldText(reduction.HeldAccess{Reductions: []reduction.Reduction{{Before: first, Lowered: first}}}))
	for name, text := range map[string]string{
		"empty":            "",
		"cut":              whole[:len(whole)/2],
		"another version":  strings.Replace(whole, `"version":1`, `"version":2`, 1),
		"another member":   strings.Replace(whole, `"version":1`, `"version":1,"more":1`, 1),
		"no settings":      `{"version":1,"unknown":false,"reductions":[{"before":{},"lowered":{}}]}`,
		"half a pair":      strings.Replace(whole, `"lowered":`, `"other":`, 1),
		"more than a pair": strings.Replace(whole, `"before":`, `"more":1,"before":`, 1),
		"no list":          `{"version":1,"unknown":true,"reductions":null}`,
		"no object":        `[]`,
		"more than it can": whole + strings.Repeat(" ", heldMaximum),
		"unknown":          `{"version":1,"unknown":true,"reductions":[]}`,
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if held := mark.ReadHeld(); !held.Unknown || len(held.Reductions) != 0 {
			t.Error(name, held)
		}
	}
	for name, place := range map[string]func() error{
		"open to others": func() error { return os.WriteFile(path, []byte(whole), 0o644) },
		"a link": func() error {
			if err := os.WriteFile(filepath.Join(root, "elsewhere"), []byte(whole), 0o600); err != nil {
				return err
			}
			return os.Symlink("elsewhere", path)
		},
		"a folder":   func() error { return os.Mkdir(path, 0o700) },
		"unreadable": func() error { return os.WriteFile(path, []byte(whole), 0) },
	} {
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := place(); err != nil {
			t.Fatal(err)
		}
		if held := mark.ReadHeld(); !held.Unknown || len(held.Reductions) != 0 {
			t.Error(name, held)
		}
	}
}

// What does not fit is held without its name, and never dropped.
func TestAMarkThatDoesNotFitIsWrittenAsUnknown(t *testing.T) {
	_, file, first := folder(t)
	many := reduction.HeldAccess{}
	for size := 0; size <= heldMaximum; size += len(document.Compact(first)) {
		many.Reductions = append(many.Reductions, reduction.Reduction{
			Before:  first,
			Lowered: first,
		})
	}
	if err := file.Held().SaveHeld(many); err != nil {
		t.Fatal(err)
	}
	if held := file.Held().ReadHeld(); !held.Unknown || len(held.Reductions) != 0 {
		t.Fatal(held)
	}
}

// The settings are read, saved and recovered beside a mark, and the mark beside
// settings of every state.
func TestTheSettingsAreReadBesideAMark(t *testing.T) {
	_, file, first := folder(t)
	if err := file.Held().SaveHeld(reduction.HeldAccess{Unknown: true}); err != nil {
		t.Fatal(err)
	}
	if loaded, err := file.LoadDocument(); err != nil || loaded != nil {
		t.Fatal(loaded, err)
	}
	if _, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: first,
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() (*document.Object, error){
		"load":     file.LoadDocument,
		"existing": file.Existing,
	} {
		if loaded, err := read(); err != nil || !document.Same(loaded, first) {
			t.Fatal(name, err)
		}
	}
	if held := file.Held().ReadHeld(); !held.Unknown {
		t.Fatal(held)
	}
}
