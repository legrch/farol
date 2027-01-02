package settings

import (
	"os"
	"path/filepath"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Only what a write that never ended left goes, and only beside a document that
// is read: otherwise a leftover may be the only copy of the settings.
func TestSweepRemovesOnlyTheLeftoversOfItsOwnWrites(t *testing.T) {
	const id = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	leftovers := []string{".config.json." + id + ".tmp", ".resume-held." + id + ".tmp"}
	others := []string{
		"config.json." + id + ".tmp", ".config.json." + id + ".tmp.bak", ".config.json.tmp", ".config.json.first.tmp",
		".config.json.0f8b6c52-3a1d-1e7b-9c14-2d5a8f6b1e90.tmp", ".other.json." + id + ".tmp", heldName,
	}
	const linked, open, twice, inside = ".config.json.1f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90.tmp", ".config.json.2f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90.tmp",
		".resume-held.3f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90.tmp", ".resume-held.4f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90.tmp"
	for name, content := range map[string]string{
		"whole":   "",
		"missing": "-",
		"damaged": "{",
	} {
		t.Run(name, func(t *testing.T) {
			root, file, first := folder(t)
			if _, err := file.SaveDocument(repoport.SaveDocumentParams{
				Document: first,
				Fence:    repoport.DocumentFence{},
			}); err != nil {
				t.Fatal(err)
			}
			put := func(name, text string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), mode); err != nil {
					t.Fatal(err)
				}
			}
			for _, one := range append(leftovers, others...) {
				put(one, "kept", 0o600)
			}
			put(open, "kept", 0o644)
			for _, err := range []error{
				os.Symlink(heldName, filepath.Join(root, linked)),
				os.Link(filepath.Join(root, ".config.json.tmp"), filepath.Join(root, twice)),
				os.Mkdir(filepath.Join(root, inside), 0o700),
				os.WriteFile(filepath.Join(root, inside, leftovers[0]), nil, 0o600),
			} {
				if err != nil {
					t.Fatal(err)
				}
			}
			switch content {
			case "":
			case "-":
				if err := os.Remove(file.path()); err != nil {
					t.Fatal(err)
				}
			default:
				put("config.json", content, 0o600)
			}
			file.Sweep()
			for _, one := range leftovers {
				if _, err := os.Lstat(filepath.Join(root, one)); os.IsNotExist(err) != (content == "") {
					t.Error(one, err)
				}
			}
			for _, one := range append(others, linked, open, twice, inside, filepath.Join(inside, leftovers[0])) {
				if _, err := os.Lstat(filepath.Join(root, one)); err != nil {
					t.Error("removed", one, err)
				}
			}
			if content == "" && saved(t, root) != string(document.File(first)) {
				t.Error("the settings changed")
			}
		})
	}
}

// The names of the pattern are those that a write gives.
func TestSweepKnowsTheNamesOfItsWrites(t *testing.T) {
	root, file, first := folder(t)
	if _, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: first,
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
	for _, of := range []string{name, heldName} {
		if _, err := file.stage(of, []byte("cut")); err != nil {
			t.Fatal(err)
		}
	}
	if entries, _ := os.ReadDir(root); len(entries) != 3 {
		t.Fatal(entries)
	}
	file.Sweep()
	if entries, _ := os.ReadDir(root); len(entries) != 1 || entries[0].Name() != name {
		t.Fatal(entries)
	}
}
