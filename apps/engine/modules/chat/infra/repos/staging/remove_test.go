//go:build darwin || linux

package staging

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestAChangedOrMissingCopyIsRefused(t *testing.T) {
	r, _, pick := scene(t)
	files, err := r.StageFiles(ctx, repoport.StageFilesParams{
		ID:    operationID,
		Paths: []string{pick("a.txt", "first")},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := files[0].Path
	for _, row := range []struct {
		change func() error
		want   error
	}{
		{func() error { return os.WriteFile(path, []byte("other"), 0o600) }, domain.ErrAttachmentMissing},
		{func() error { return os.WriteFile(path, []byte("longer content"), 0o600) }, domain.ErrAttachmentMissing},
		{func() error { return errors.Join(os.WriteFile(path, []byte("first"), 0o600), os.Chmod(path, 0o640)) }, domain.ErrAttachmentStaging},
		{func() error { return errors.Join(os.Chmod(path, 0o600), os.Link(path, path+".second")) }, domain.ErrAttachmentStaging},
		{func() error { return errors.Join(os.Remove(path), os.Symlink(path+".second", path)) }, domain.ErrAttachmentStaging},
		{func() error { return os.Remove(path) }, domain.ErrAttachmentMissing},
	} {
		if err := row.change(); err != nil {
			t.Fatal(err)
		}
		if err := r.VerifyFiles(ctx, files); err != row.want {
			t.Error(err, row.want)
		}
	}
}

func TestACopyThatCannotBeRemovedStaysAndKeepsItsOperation(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	r, root, pick := scene(t)
	source := pick("receipt.txt", "receipt")
	files, err := r.StageFiles(ctx, repoport.StageFilesParams{
		ID:    operationID,
		Paths: []string{source},
	})
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(root, operationID)
	if err := os.Chmod(own, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(own, 0o700) })
	if err := r.RemoveFiles(ctx, operationID); err != domain.ErrAttachmentStaging {
		t.Fatal(err)
	}
	// What stayed is whole, and no second staging takes its place.
	if err := r.VerifyFiles(ctx, files); err != nil {
		t.Fatal(err)
	}
	if _, err := r.StageFiles(ctx, repoport.StageFilesParams{
		ID:    operationID,
		Paths: []string{source},
	}); err != domain.ErrAttachmentStaging {
		t.Fatal(err)
	}
	if _, err := r.StageFiles(ctx, repoport.StageFilesParams{
		ID:    otherID,
		Paths: []string{source},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.VerifyFiles(ctx, files); err != nil {
		t.Fatal(err)
	}
}
