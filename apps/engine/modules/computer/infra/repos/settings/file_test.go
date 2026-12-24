package settings

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		if write.Publication != repo.DocumentNotWritten || saved(t, root) != string(document.File(first)) {
			t.Fatal(label, write.Publication)
		}
	}
	// The source changes between the check and the replacement.
	moved := first.With("general.openAtLaunch", "computer")
	write := file.SaveConditional(first, next, repo.DocumentFence{BeforeWrite: func() error {
		return os.WriteFile(filepath.Join(root, name), document.File(moved), 0o600)
	}})
	if write.Publication != repo.DocumentCommitted {
		t.Fatal("the last word before the replacement is the caller's fence", write.Publication)
	}
	after := next.With("revision", uint64(3))
	write = file.SaveConditional(next, after, repo.DocumentFence{})
	if write.Publication != repo.DocumentCommitted || !document.Same(write.Document, after) {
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
	if write.Publication != repo.DocumentUnknown {
		t.Fatal(write.Publication)
	}
	if again := file.SaveConditional(first, next, repo.DocumentFence{}); again.Publication != repo.DocumentUnknown {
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
