//go:build darwin || linux

package preservation

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func sourceFixture(t *testing.T) (sourceTree, *destination, string) {
	t.Helper()
	root, dir := inventoryFixture(t)
	wrapper, out := inventoryFixture(t)
	for _, path := range []string{root, wrapper} {
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(root, "farol-state")
	lock := filepath.Join(state, "authority", "mutation.lock")
	for _, path := range []string{lock, filepath.Join(root, "other", "mutation.lock")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	mutation, err := os.Open(lock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mutation.Close() })
	if err := os.WriteFile(filepath.Join(state, "config.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other", "data"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../missing", filepath.Join(root, "other", "dangling")); err != nil {
		t.Fatal(err)
	}
	tree, err := inventory(t.Context(), dir, root, &budget{})
	if err != nil {
		t.Fatal(err)
	}
	return sourceTree{root: dir, path: root, entries: tree, mutation: mutation}, &destination{parent: out, name: "profile", ctx: t.Context(), guard: func() error { return nil }}, wrapper
}

func TestTransferPreservesProfileExceptOwnedMutation(t *testing.T) {
	s, d, wrapper := sourceFixture(t)
	ctx := t.Context()
	before, err := s.transfer(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := s.transfer(ctx, d)
	if err != nil || sum != before {
		t.Fatal(sum, before, err)
	}
	settings := sha256.Sum256([]byte("{}"))
	if d.settings != hex.EncodeToString(settings[:]) {
		t.Fatal("settings changed")
	}
	if _, err := os.Stat(s.mutation.Name()); err != nil {
		t.Fatal("live mutation removed", err)
	}
	saved := filepath.Join(wrapper, "profile")
	if _, err := os.Lstat(filepath.Join(saved, "farol-state", "authority", "mutation.lock")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("saved transient lock", err)
	}
	if _, err := os.Stat(filepath.Join(saved, "other", "mutation.lock")); err != nil {
		t.Fatal("hid unrelated directory", err)
	}
	if link, err := os.Readlink(filepath.Join(saved, "other", "dangling")); err != nil || link != "../missing" {
		t.Fatal(link, err)
	}
	// Simulate release by the fixture's owner. Only the original loses its
	// own lock. The independently reopened saved tree must remain readable.
	if err := os.Remove(s.mutation.Name()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.transfer(ctx, nil); err == nil {
		t.Fatal("reused old drain proof")
	}
	copyRoot, err := os.Open(saved)
	if err != nil {
		t.Fatal(err)
	}
	defer copyRoot.Close()
	got, err := fingerprint(ctx, copyRoot, saved, d.saved)
	if err != nil || got != sum {
		t.Fatal(got, sum, err)
	}
	if err := os.WriteFile(filepath.Join(saved, "other", "data"), []byte("HELLO"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := fingerprint(ctx, copyRoot, saved, d.saved); err == nil {
		t.Fatal("accepted changed saved copy")
	}
}

func TestTransferCannotHideForeignMutation(t *testing.T) {
	for _, name := range []string{"changed", "occupied", "replaced", "closed"} {
		t.Run(name, func(t *testing.T) {
			s, d, wrapper := sourceFixture(t)
			marker := s.mutation.Name()
			switch name {
			case "changed", "occupied":
				if err := os.WriteFile(filepath.Join(marker, "sentinel"), []byte("untouched"), 0600); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				if err := os.Rename(marker, marker+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(marker, 0700); err != nil {
					t.Fatal(err)
				}
			case "closed":
				if err := s.mutation.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if name == "occupied" || name == "replaced" {
				var err error
				s.entries, err = inventory(t.Context(), s.root, s.path, &budget{})
				if err != nil {
					t.Fatal(err)
				}
			}
			if sum, err := s.transfer(t.Context(), d); err == nil || sum != "" {
				t.Fatal("unwitnessed mutation")
			}
			if files, err := os.ReadDir(wrapper); err != nil || len(files) != 0 {
				t.Fatal(files, err)
			}
			if name == "changed" || name == "occupied" {
				if data, err := os.ReadFile(filepath.Join(marker, "sentinel")); err != nil || string(data) != "untouched" {
					t.Fatal(err)
				}
			}
		})
	}
}
