package settings

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestLoadRefusesAFileItMayNotTrust(t *testing.T) {
	_, _, first := folder(t)
	text := document.File(first)
	for label, row := range map[string]struct {
		make func(root, path string) error
		want error
	}{
		"others can read": {func(_, path string) error {
			return errors.Join(os.WriteFile(path, text, 0o600), os.Chmod(path, 0o644))
		}, domain.ErrSettingsUnsafe},
		"a link": {func(root, path string) error {
			other := filepath.Join(root, "other")
			return errors.Join(os.WriteFile(other, text, 0o600), os.Symlink(other, path))
		}, domain.ErrSettingsUnsafe},
		"two names": {func(root, path string) error {
			return errors.Join(os.WriteFile(path, text, 0o600), os.Link(path, filepath.Join(root, "other")))
		}, domain.ErrSettingsUnsafe},
		"a folder": {func(_, path string) error { return os.Mkdir(path, 0o700) }, domain.ErrSettingsUnsafe},
		"too large": {func(_, path string) error {
			return os.WriteFile(path, append(text, strings.Repeat(" ", maximum)...), 0o600)
		}, domain.ErrSettingsCorrupt},
		"not a document": {func(_, path string) error { return os.WriteFile(path, []byte("{"), 0o600) }, domain.ErrSettingsCorrupt},
		"an older preview": {func(root, _ string) error {
			return os.WriteFile(filepath.Join(root, legacy), []byte("{}"), 0o600)
		}, domain.ErrSettingsRename},
	} {
		root, file, _ := folder(t)
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := row.make(root, filepath.Join(root, name)); err != nil {
			t.Fatal(label, err)
		}
		if loaded, err := file.LoadDocument(); loaded != nil || !errors.Is(err, row.want) {
			t.Error(label, err)
		}
		if _, err := file.Existing(); !errors.Is(err, row.want) {
			t.Error(label, "existing", err)
		}
	}
}

func TestExistingRepairsNothing(t *testing.T) {
	root, file, first := folder(t)
	if _, err := file.Existing(); err == nil {
		t.Fatal("a missing state folder was made")
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if loaded, err := file.Existing(); err != nil || loaded != nil {
		t.Fatal(loaded, err)
	}
	if _, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: first,
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
	if loaded, err := file.Existing(); err != nil || !document.Same(loaded, first) {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Existing(); !errors.Is(err, domain.ErrSettingsUnsafe) {
		t.Fatal(err)
	}
	// Load makes the folder private instead.
	if _, err := file.LoadDocument(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(root); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal(err)
	}
}

// The size that was seen before the reading is not the size that is read: a
// file may grow in between.
func TestTheReadingItselfIsBounded(t *testing.T) {
	grown := strings.NewReader(strings.Repeat(" ", 4*maximum))
	raw, err := bounded(grown)
	if !errors.Is(err, domain.ErrSettingsCorrupt) || raw != nil {
		t.Fatal("an oversized reading was accepted", len(raw), err)
	}
	if taken := 4*maximum - grown.Len(); taken > maximum+1 {
		t.Fatal("read past the limit", taken)
	}
	if raw, err := bounded(strings.NewReader(strings.Repeat(" ", maximum))); err != nil || len(raw) != maximum {
		t.Fatal(len(raw), err)
	}
}

// The Computer of a state folder is read from its document, and the read makes
// nothing: a document that cannot be read is an error, never no document.
func TestSavedComputer(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	listed := func() []string {
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}
	if id, err := (Reader{}).SavedComputer(root); id != "" || err != nil || len(listed()) != 0 {
		t.Fatal(id, err, listed())
	}
	if id, err := (Reader{}).SavedComputer(filepath.Join(root, "absent")); id != "" || err != domain.ErrProfileStorage {
		t.Fatal(id, err)
	}
	const computer = "0b0f8d5e-6c1a-4f0e-9d3b-1a2b3c4d5e6f"
	saved, err := document.Default(computer)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "config.json")
	if err := os.WriteFile(path, document.File(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	if id, err := (Reader{}).SavedComputer(root); id != computer || err != nil {
		t.Fatal(id, err)
	}
	newer := bytes.Replace(document.File(saved), []byte(`"schema": 1`), []byte(`"schema": 2`), 1)
	for _, raw := range [][]byte{[]byte("{"), newer} {
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if id, err := (Reader{}).SavedComputer(root); id != "" || err == nil {
			t.Fatal(id, err)
		}
		if kept, err := os.ReadFile(path); err != nil || !bytes.Equal(kept, raw) || len(listed()) != 1 {
			t.Fatal(err, listed())
		}
	}
}

func TestExistingDetectsReplacementAndModification(t *testing.T) {
	for _, action := range []string{"stable", "replace", "rewrite"} {
		t.Run(action, func(t *testing.T) {
			root, file, first := folder(t)
			raw := document.File(first)
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file.path(), raw, 0600); err != nil {
				t.Fatal(err)
			}
			other := bytes.Replace(raw, []byte(first.Text("computer.computerId")), []byte("00000000-0000-4000-8000-000000000002"), 1)
			if len(raw) != len(other) || bytes.Equal(raw, other) {
				t.Fatal("expected a different document of the same size")
			}
			file.afterRead = func() {
				switch action {
				case "replace":
					next := filepath.Join(root, "next")
					if err := os.WriteFile(next, other, 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(next, file.path()); err != nil {
						t.Fatal(err)
					}
				case "rewrite":
					if err := os.WriteFile(file.path(), other, 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chtimes(file.path(), time.Time{}, time.Unix(1, 0)); err != nil {
						t.Fatal(err)
					}
				}
			}
			got, err := file.Existing()
			if action == "stable" {
				if err != nil || got == nil || !bytes.Equal(document.File(got), raw) {
					t.Fatal(got, err)
				}
			} else if got != nil || !errors.Is(err, domain.ErrSettingsUnsafe) {
				t.Fatal(got, err)
			}
		})
	}
}
