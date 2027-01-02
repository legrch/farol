package settings

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/pkg/durable"
)

func TestSaveReplacesOnePrivateFile(t *testing.T) {
	root, file, first := folder(t)
	if _, err := Open("relative"); err == nil {
		t.Fatal("a relative state folder")
	}
	if loaded, err := file.LoadDocument(); err != nil || loaded != nil {
		t.Fatal(loaded, err)
	}
	asked := []string{}
	attempted, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: first,
		Fence: repoport.DocumentFence{
			BeforeWrite:       func() error { asked = append(asked, "write"); return nil },
			BeforePublication: func() error { asked = append(asked, "publication"); return nil },
		},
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
	if loaded, err := file.LoadDocument(); err != nil || !document.Same(loaded, first) {
		t.Fatal(err)
	}
}

func TestSaveConditionalReplacesOnlyTheExpectedDocument(t *testing.T) {
	root, file, first := folder(t)
	if _, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: first,
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
	next := first.With("revision", uint64(2))
	stop := func() error { return errors.New("STOP") }
	for label, write := range map[string]repoport.DocumentWrite{
		"two revisions": file.ReplaceDocument(repoport.ReplaceDocumentParams{
			Expected: first,
			Next:     first.With("revision", uint64(3)),
			Fence:    repoport.DocumentFence{},
		}),
		"another source": file.ReplaceDocument(repoport.ReplaceDocumentParams{
			Expected: first.With("general.openAtLaunch", "computer"),
			Next:     next,
			Fence:    repoport.DocumentFence{},
		}),
		"fence": file.ReplaceDocument(repoport.ReplaceDocumentParams{
			Expected: first,
			Next:     next,
			Fence:    repoport.DocumentFence{BeforeWrite: stop},
		}),
	} {
		if write.Written != document.NotWritten || saved(t, root) != string(document.File(first)) {
			t.Fatal(label, write.Written)
		}
	}
	// The source changes between the check and the replacement.
	moved := first.With("general.openAtLaunch", "computer")
	write := file.ReplaceDocument(repoport.ReplaceDocumentParams{
		Expected: first,
		Next:     next,
		Fence: repoport.DocumentFence{BeforeWrite: func() error {
			return os.WriteFile(filepath.Join(root, name), document.File(moved), 0o600)
		}},
	})
	if write.Written != document.Committed {
		t.Fatal("the last word before the replacement is the caller's fence", write.Written)
	}
	after := next.With("revision", uint64(3))
	write = file.ReplaceDocument(repoport.ReplaceDocumentParams{
		Expected: next,
		Next:     after,
		Fence:    repoport.DocumentFence{},
	})
	if write.Written != document.Committed || !document.Same(write.Document, after) {
		t.Fatal(write.Written)
	}
}

// A replacement that was submitted and failed is unknown, and so is everything
// after it: bytes that can be seen do not settle it.
func TestASubmittedReplacementThatFailedIsUnknown(t *testing.T) {
	root, file, first := folder(t)
	if _, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: first,
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
	next := first.With("revision", uint64(2))
	write := file.ReplaceDocument(repoport.ReplaceDocumentParams{
		Expected: first,
		Next:     next,
		Fence: repoport.DocumentFence{BeforePublication: func() error {
			// The rename finds a folder where the file was.
			path := filepath.Join(root, name)
			return errors.Join(os.Remove(path), os.MkdirAll(filepath.Join(path, "kept"), 0o700))
		}},
	})
	if write.Written != document.Unknown {
		t.Fatal(write.Written)
	}
	if again := file.ReplaceDocument(repoport.ReplaceDocumentParams{
		Expected: first,
		Next:     next,
		Fence:    repoport.DocumentFence{},
	}); again.Written != document.Unknown {
		t.Fatal(again.Written)
	}
}

// Room is a write that leaves nothing behind and does not touch the document.
func TestRoomWritesBesideTheDocumentAndLeavesNothing(t *testing.T) {
	root, file, first := folder(t)
	if _, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: first,
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
	if err := file.CheckRoom(); err != nil {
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
	if file.CheckRoom() == nil {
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
	if err := durable.Write(blank, make([]byte, room), blank.Sync); err != nil {
		t.Fatal(err)
	}
}
