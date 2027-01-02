//go:build darwin || linux

package staging

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

const (
	operationID = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	otherID     = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
)

var ctx = context.Background()

// scene is a state directory and a folder of files the owner could pick.
func scene(t *testing.T) (*Repo, string, func(name, content string) string) {
	t.Helper()
	state, picked := t.TempDir(), t.TempDir()
	r, err := New(state)
	if err != nil {
		t.Fatal(err)
	}
	return r, filepath.Join(state, "attachment-staging"), func(name, content string) string {
		path := filepath.Join(picked, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(path, "is there", err)
	}
}

func TestAStateDirectoryMustBeClean(t *testing.T) {
	for _, state := range []string{"", "relative", "/a/b/"} {
		if _, err := New(state); err != ErrDirectory {
			t.Error(state, err)
		}
	}
}

func TestTheExactBytesAreCopiedPrivately(t *testing.T) {
	r, root, pick := scene(t)
	image, note := "\x89PNG\r\n\x1a\nimage", "private note"
	files, err := r.StageFiles(ctx, repoport.StageFilesParams{
		ID:    operationID,
		Paths: []string{pick("a.png", image), pick("b.txt", note)},
	})
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(root, operationID)
	want := []task.File{
		{
			Name:   "a.png",
			MIME:   "image/png",
			Bytes:  int64(len(image)),
			SHA256: digest.Of([]byte(image)),
			Path:   filepath.Join(own, "a.png"),
		},
		{
			Name:   "b.txt",
			MIME:   "text/plain",
			Bytes:  int64(len(note)),
			SHA256: digest.Of([]byte(note)),
			Path:   filepath.Join(own, "b.txt"),
		},
	}
	if len(files) != 2 || files[0] != want[0] || files[1] != want[1] {
		t.Fatal(files)
	}
	for _, file := range files {
		data, err := os.ReadFile(file.Path)
		if err != nil || digest.Of(data) != file.SHA256 || mode(t, file.Path) != 0o600 {
			t.Fatal(file.Name, err)
		}
	}
	if mode(t, root) != 0o700 || mode(t, own) != 0o700 || r.VerifyFiles(ctx, files) != nil {
		t.Fatal("not private")
	}
	// An operation stages once.
	if _, err := r.StageFiles(ctx, repoport.StageFilesParams{
		ID:    operationID,
		Paths: []string{pick("c.txt", "x")},
	}); err != domain.ErrAttachmentStaging {
		t.Fatal(err)
	}
	if r.VerifyFiles(ctx, files) != nil {
		t.Fatal("the first copies were touched")
	}
}

// midway is a context that ends before the second file, after running then.
type midway struct {
	context.Context
	asked int
	then  func()
}

func (m *midway) Err() error {
	if m.asked++; m.asked < 2 {
		return nil
	}
	m.then()
	return context.Canceled
}

func TestRemovalAndSweepTouchOnlyOperations(t *testing.T) {
	r, root, pick := scene(t)
	// Nothing was ever staged: there is nothing to remove, and nothing is made.
	if r.RemoveFiles(ctx, operationID) != nil || r.SweepFiles(ctx) != nil {
		t.Fatal("an absent root failed")
	}
	absent(t, root)
	for _, id := range []string{operationID, otherID} {
		if _, err := r.StageFiles(ctx, repoport.StageFilesParams{
			ID:    id,
			Paths: []string{pick("a.txt", "x")},
		}); err != nil {
			t.Fatal(err)
		}
	}
	kept := filepath.Join(root, "kept")
	if err := os.Mkdir(kept, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := r.RemoveFiles(ctx, "kept"); err != domain.ErrAttachmentStaging {
		t.Fatal(err)
	}
	if err := r.RemoveFiles(ctx, operationID); err != nil {
		t.Fatal(err)
	}
	absent(t, filepath.Join(root, operationID))
	if err := r.SweepFiles(ctx); err != nil {
		t.Fatal(err)
	}
	absent(t, filepath.Join(root, otherID))
	if _, err := os.Stat(kept); err != nil {
		t.Fatal(err)
	}
}

func TestARootThatIsALinkIsNotEntered(t *testing.T) {
	r, root, pick := scene(t)
	elsewhere := t.TempDir()
	if err := errors.Join(os.Mkdir(filepath.Join(elsewhere, operationID), 0o700), os.Symlink(elsewhere, root)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.StageFiles(ctx, repoport.StageFilesParams{
		ID:    operationID,
		Paths: []string{pick("a.txt", "x")},
	}); err != domain.ErrAttachmentStaging {
		t.Fatal(err)
	}
	if r.RemoveFiles(ctx, operationID) != domain.ErrAttachmentStaging || r.SweepFiles(ctx) != domain.ErrAttachmentStaging {
		t.Fatal("a link was entered")
	}
	if _, err := os.Stat(filepath.Join(elsewhere, operationID)); err != nil {
		t.Fatal(err)
	}
}
