package settings

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func folder(t *testing.T) (string, *File, *document.Object) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "state")
	file, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	first, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	return root, file, first
}

func saved(t *testing.T, root string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestSaveReplacesOnePrivateFile(t *testing.T) {
	root, file, first := folder(t)
	if _, err := Open("relative"); err == nil {
		t.Fatal("a relative state folder")
	}
	if loaded, err := file.Load(); err != nil || loaded != nil {
		t.Fatal(loaded, err)
	}
	asked := []string{}
	attempted, err := file.Save(first, repo.DocumentFence{
		BeforeWrite:       func() error { asked = append(asked, "write"); return nil },
		BeforePublication: func() error { asked = append(asked, "publication"); return nil },
	})
	if err != nil || !attempted || strings.Join(asked, " ") != "write publication" {
		t.Fatal(attempted, err, asked)
	}
	info, err := os.Stat(filepath.Join(root, name))
	if err != nil || info.Mode().Perm() != 0o600 || saved(t, root) != string(document.File(first)) {
		t.Fatal(err)
	}
	directory, err := os.Stat(root)
	if err != nil || directory.Mode().Perm() != 0o700 {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 1 {
		t.Fatal("a sibling was left behind")
	}
	if loaded, err := file.Load(); err != nil || !document.Same(loaded, first) {
		t.Fatal(err)
	}
}

func TestAConfirmationAndAnInterruptedCheckSurviveReopening(t *testing.T) {
	root, file, first := folder(t)
	const proof = `{"tunnelId":"tunnel_fixture","connectorGeneration":2,"confirmedAt":"2026-12-20T10:00:00.000Z"}`
	value, err := document.Decode([]byte(proof))
	if err != nil {
		t.Fatal(err)
	}
	const key = "connectors.secureMcp."
	current := first.With(key+"generation", 2.0).With(key+"tunnelId", "tunnel_fixture").
		With(key+"credential", "stored").With(key+"confirmed", value).
		With("setup.verify.outcomeUnknown", true)
	if _, err := file.Save(current, repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	before := saved(t, root)
	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := reopened.Load()
	if err != nil || loaded == nil {
		t.Fatal(err)
	}
	if !loaded.Flag("setup.verify.outcomeUnknown") || string(document.Compact(loaded.At(key+"confirmed"))) != proof {
		t.Fatal("lost the interrupted check or the connector confirmation")
	}
	if _, err := reopened.Save(loaded, repo.DocumentFence{}); err != nil || saved(t, root) != before {
		t.Fatal("the saved settings changed on restart", err)
	}
}

func TestARefusedFenceWritesNothing(t *testing.T) {
	root, file, first := folder(t)
	if _, err := file.Save(first, repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("STOP")
	refuse := func() error { return stop }
	for _, fence := range []repo.DocumentFence{{BeforeWrite: refuse}, {BeforePublication: refuse}} {
		attempted, err := file.Save(first.With("revision", uint64(2)), fence)
		if attempted || !errors.Is(err, stop) || saved(t, root) != string(document.File(first)) {
			t.Fatal(attempted, err)
		}
	}
	if attempted, err := file.Save(first.With("extra", 1.0), repo.DocumentFence{}); attempted || err == nil {
		t.Fatal("another shape was written")
	}
	large := first.With("tasks", strings.Repeat("x", maximum))
	if attempted, err := file.Save(large, repo.DocumentFence{}); attempted || !errors.Is(err, settings.TooLarge) {
		t.Fatal(err)
	}
	file.Fence()
	if attempted, err := file.Save(first, repo.DocumentFence{}); attempted || !errors.Is(err, settings.WriteUnknown) {
		t.Fatal(err)
	}
}

func TestLoadRefusesAFileItMayNotTrust(t *testing.T) {
	_, _, first := folder(t)
	text := document.File(first)
	for label, row := range map[string]struct {
		make func(root, path string) error
		want error
	}{
		"others can read": {func(_, path string) error {
			return errors.Join(os.WriteFile(path, text, 0o600), os.Chmod(path, 0o644))
		}, settings.Unsafe},
		"a link": {func(root, path string) error {
			other := filepath.Join(root, "other")
			return errors.Join(os.WriteFile(other, text, 0o600), os.Symlink(other, path))
		}, settings.Unsafe},
		"two names": {func(root, path string) error {
			return errors.Join(os.WriteFile(path, text, 0o600), os.Link(path, filepath.Join(root, "other")))
		}, settings.Unsafe},
		"a folder": {func(_, path string) error { return os.Mkdir(path, 0o700) }, settings.Unsafe},
		"too large": {func(_, path string) error {
			return os.WriteFile(path, append(text, strings.Repeat(" ", maximum)...), 0o600)
		}, settings.Corrupt},
		"not a document": {func(_, path string) error { return os.WriteFile(path, []byte("{"), 0o600) }, settings.Corrupt},
		"an older preview": {func(root, _ string) error {
			return os.WriteFile(filepath.Join(root, legacy), []byte("{}"), 0o600)
		}, settings.RenameRequired},
	} {
		root, file, _ := folder(t)
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := row.make(root, filepath.Join(root, name)); err != nil {
			t.Fatal(label, err)
		}
		if loaded, err := file.Load(); loaded != nil || !errors.Is(err, row.want) {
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
	if _, err := file.Save(first, repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	if loaded, err := file.Existing(); err != nil || !document.Same(loaded, first) {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Existing(); !errors.Is(err, settings.Unsafe) {
		t.Fatal(err)
	}
	// Load makes the folder private instead.
	if _, err := file.Load(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(root); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal(err)
	}
}

func TestSaveConditionalReplacesOnlyTheExpectedDocument(t *testing.T) {
	root, file, first := folder(t)
	if _, err := file.Save(first, repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	next := first.With("revision", uint64(2))
	stop := func() error { return errors.New("STOP") }
	for label, write := range map[string]repo.DocumentWrite{
		"two revisions":  file.SaveConditional(first, first.With("revision", uint64(3)), repo.DocumentFence{}),
		"another source": file.SaveConditional(first.With("general.openAtLaunch", "computer"), next, repo.DocumentFence{}),
		"fence":          file.SaveConditional(first, next, repo.DocumentFence{BeforeWrite: stop}),
	} {
		if write.Publication != settings.DocumentNotWritten || saved(t, root) != string(document.File(first)) {
			t.Fatal(label, write.Publication)
		}
	}
	// The source changes between the check and the replacement.
	moved := first.With("general.openAtLaunch", "computer")
	write := file.SaveConditional(first, next, repo.DocumentFence{BeforeWrite: func() error {
		return os.WriteFile(filepath.Join(root, name), document.File(moved), 0o600)
	}})
	if write.Publication != settings.DocumentCommitted {
		t.Fatal("the last word before the replacement is the caller's fence", write.Publication)
	}
	after := next.With("revision", uint64(3))
	write = file.SaveConditional(next, after, repo.DocumentFence{})
	if write.Publication != settings.DocumentCommitted || !document.Same(write.Document, after) {
		t.Fatal(write.Publication)
	}
}

// A replacement that was submitted and failed is unknown, and so is everything
// after it: bytes that can be seen do not settle it.
func TestASubmittedReplacementThatFailedIsUnknown(t *testing.T) {
	root, file, first := folder(t)
	if _, err := file.Save(first, repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	next := first.With("revision", uint64(2))
	write := file.SaveConditional(first, next, repo.DocumentFence{BeforePublication: func() error {
		// The rename finds a folder where the file was.
		path := filepath.Join(root, name)
		return errors.Join(os.Remove(path), os.MkdirAll(filepath.Join(path, "kept"), 0o700))
	}})
	if write.Publication != settings.DocumentUnknown {
		t.Fatal(write.Publication)
	}
	if again := file.SaveConditional(first, next, repo.DocumentFence{}); again.Publication != settings.DocumentUnknown {
		t.Fatal(again.Publication)
	}
}

// The size that was seen before the reading is not the size that is read: a
// file may grow in between.
func TestTheReadingItselfIsBounded(t *testing.T) {
	grown := strings.NewReader(strings.Repeat(" ", 4*maximum))
	raw, err := bounded(grown)
	if !errors.Is(err, settings.Corrupt) || raw != nil {
		t.Fatal("an oversized reading was accepted", len(raw), err)
	}
	if taken := 4*maximum - grown.Len(); taken > maximum+1 {
		t.Fatal("read past the limit", taken)
	}
	if raw, err := bounded(strings.NewReader(strings.Repeat(" ", maximum))); err != nil || len(raw) != maximum {
		t.Fatal(len(raw), err)
	}
}

// Room is a write that leaves nothing behind and does not touch the document.
func TestRoomWritesBesideTheDocumentAndLeavesNothing(t *testing.T) {
	root, file, first := folder(t)
	if _, err := file.Save(first, repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	if err := file.Room(); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 1 || saved(t, root) != string(document.File(first)) {
		t.Fatal("something changed", entries)
	}
	if os.Geteuid() == 0 {
		return
	}
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(root, 0o700) }()
	if file.Room() == nil {
		t.Fatal("a folder that takes no write has room")
	}
}

// A process that ends while the test write is under way leaves nothing: the file
// that takes it has no name before anything is written.
func TestTheTestWriteHasNoName(t *testing.T) {
	root, file, _ := folder(t)
	if err := file.prepare(); err != nil {
		t.Fatal(err)
	}
	blank, err := file.nameless()
	if err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Error("a name is left", entries)
	}
	if err := written(blank, make([]byte, room)); err != nil {
		t.Fatal(err)
	}
}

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
	for name, content := range map[string]string{"whole": "", "missing": "-", "damaged": "{"} {
		t.Run(name, func(t *testing.T) {
			root, file, first := folder(t)
			if _, err := file.Save(first, repo.DocumentFence{}); err != nil {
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
	if _, err := file.Save(first, repo.DocumentFence{}); err != nil {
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
	if id, err := SavedComputer(root); id != "" || err != nil || len(listed()) != 0 {
		t.Fatal(id, err, listed())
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
	if id, err := SavedComputer(root); id != computer || err != nil {
		t.Fatal(id, err)
	}
	newer := bytes.Replace(document.File(saved), []byte(`"schema": 1`), []byte(`"schema": 2`), 1)
	for _, raw := range [][]byte{[]byte("{"), newer} {
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if id, err := SavedComputer(root); id != "" || err == nil {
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
			} else if got != nil || !errors.Is(err, settings.Unsafe) {
				t.Fatal(got, err)
			}
		})
	}
}
