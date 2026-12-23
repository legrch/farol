//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
)

var errUnsafe = repo.ErrSavedConversationUnsafe

// The directory is made private, and one that is not a directory of this user is
// not used by any call.
func TestDirectory(t *testing.T) {
	ctx := context.Background()
	record := made(t, "https://chatgpt.com/c/12345678")
	t.Run("open to others is closed", func(t *testing.T) {
		r := opened(t)
		if err := os.MkdirAll(r.root, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(r.root, 0o750); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Load(ctx); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(r.root); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatal(info.Mode(), err)
		}
	})
	for _, tc := range []struct {
		name string
		make func(t *testing.T, r *Repository)
	}{
		{"a link", func(t *testing.T, r *Repository) {
			target := t.TempDir()
			if err := os.MkdirAll(filepath.Dir(r.root), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, r.root); err != nil {
				t.Fatal(err)
			}
		}},
		{"of another user", func(_ *testing.T, r *Repository) { r.user++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := opened(t)
			tc.make(t, r)
			if got, err := r.Load(ctx); got != nil || !errors.Is(err, errUnsafe) {
				t.Fatal(got, err)
			}
			if answer := r.Save(ctx, record); answer != "refused" {
				t.Fatal(answer)
			}
			if answer := r.Clear(ctx); answer != "refused" {
				t.Fatal(answer)
			}
			if content(t, r) != "" {
				t.Fatal("something was written")
			}
		})
	}
	t.Run("a file", func(t *testing.T) {
		r := opened(t)
		if err := os.MkdirAll(filepath.Dir(r.root), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(r.root, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := r.Load(ctx); got != nil || err == nil {
			t.Fatal(got, err)
		}
		if answer := r.Save(ctx, record); answer != "refused" {
			t.Fatal(answer)
		}
	})
}
