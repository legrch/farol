//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckLocalPaths(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dirs := make([]string, 5)
	for i, name := range []string{"profile", "slot", "app", "private", "recovery"} {
		dirs[i] = filepath.Join(root, name)
		if err := os.Mkdir(dirs[i], 0700); err != nil {
			t.Fatal(err)
		}
	}
	files := []string{filepath.Join(root, "archive"), filepath.Join(root, "metadata")}
	for _, path := range files {
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	opened := make([]*os.File, 3)
	for i := range opened {
		opened[i], err = os.Open(dirs[i+2])
		if err != nil {
			t.Fatal(err)
		}
		defer opened[i].Close()
	}
	check := func(ctx context.Context, d []string, f []string) error {
		return checkLocalPaths(ctx, d[0], d[1], f[0], f[1], opened[0], opened[1], opened[2])
	}
	if err := check(context.Background(), dirs, files); err != nil {
		t.Fatalf("separate paths: %v", err)
	}
	t.Run("same directory", func(t *testing.T) {
		d := append([]string(nil), dirs...)
		d[0] = d[1]
		if check(context.Background(), d, files) == nil {
			t.Fatal("accepted overlap")
		}
	})
	t.Run("ancestor", func(t *testing.T) {
		d := append([]string(nil), dirs...)
		d[0] = root
		if check(context.Background(), d, files) == nil {
			t.Fatal("accepted parent")
		}
	})
	t.Run("symlink component", func(t *testing.T) {
		link := filepath.Join(root, "alias")
		if err := os.Symlink(dirs[0], link); err != nil {
			t.Fatal(err)
		}
		d := append([]string(nil), dirs...)
		d[0] = link
		if check(context.Background(), d, files) == nil {
			t.Fatal("accepted symlink")
		}
	})
	t.Run("file alias", func(t *testing.T) {
		alias := filepath.Join(root, "hardlink")
		if err := os.Link(files[0], alias); err != nil {
			t.Fatal(err)
		}
		if check(context.Background(), dirs, []string{files[0], alias}) == nil {
			t.Fatal("accepted hardlink")
		}
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if check(ctx, dirs, files) == nil {
			t.Fatal("accepted cancellation")
		}
	})
	t.Run("changed borrowed path", func(t *testing.T) {
		if err := os.Rename(dirs[2], dirs[2]+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dirs[2], 0700); err != nil {
			t.Fatal(err)
		}
		if check(context.Background(), dirs, files) == nil {
			t.Fatal("accepted replacement")
		}
	})
}
