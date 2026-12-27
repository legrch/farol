//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Both descriptors refer to disposable directories. No installed slot or profile is opened.
func vacantDirectories(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	open := func() *os.File {
		dir := t.TempDir()
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	return open(), open()
}

func TestCheckVacantPreservesExistingIntent(t *testing.T) {
	for _, entry := range []struct {
		name string
		slot bool
	}{
		{"ready.json", false},
		{"restore-pending.json", false},
		{"download-pending.json", false},
		{"package-cleanup-pending.json", false},
		{".ready-exchange", false},
		{".retiring-interrupted", false},
		{".retiring-record-", false},
		{".retiring-record-unrecognized", false},
		{"Farol.app.repair.json", true},
		{".farol-closed-repair.json", true},
	} {
		for _, kind := range []string{"file", "directory", "dangling"} {
			t.Run(entry.name+"/"+kind, func(t *testing.T) {
				update, applications := vacantDirectories(t)
				ctx := context.Background()
				if err := checkVacant(ctx, update, applications); err != nil {
					t.Fatal(err)
				}
				// Reuse the same descriptors after a successful scan, including at EOF.
				parent := update
				if entry.slot {
					parent = applications
				}
				path := filepath.Join(parent.Name(), entry.name)
				var err error
				switch kind {
				case "file":
					err = os.WriteFile(path, []byte("pending"), 0600)
				case "directory":
					err = os.Mkdir(path, 0700)
				case "dangling":
					err = os.Symlink("missing", path)
				}
				if err != nil {
					t.Fatal(err)
				}
				before, err := os.Lstat(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := checkVacant(ctx, update, applications); err == nil {
					t.Fatal("late intent accepted")
				}
				after, err := os.Lstat(path)
				if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
					t.Fatal("intent removed or replaced", err)
				}
				switch kind {
				case "file":
					if data, err := os.ReadFile(path); err != nil || string(data) != "pending" {
						t.Fatal("intent bytes changed", err)
					}
				case "directory":
					if children, err := os.ReadDir(path); err != nil || len(children) != 0 {
						t.Fatal("intent directory changed", err)
					}
				case "dangling":
					if target, err := os.Readlink(path); err != nil || target != "missing" {
						t.Fatal("intent link changed", err)
					}
				}
			})
		}
	}
}

func TestCheckVacantRequiresPrivateUpdateAndActiveContext(t *testing.T) {
	update, applications := vacantDirectories(t)
	receipt := filepath.Join(update.Name(), "last-update.json")
	if err := os.WriteFile(receipt, []byte("settled"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := checkVacant(ctx, update, applications); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := checkVacant(canceled, update, applications); err == nil {
		t.Fatal("canceled inspection accepted")
	}
	for _, mode := range []os.FileMode{0750, 0701} {
		if err := os.Chmod(update.Name(), mode); err != nil {
			t.Fatal(err)
		}
		if err := checkVacant(ctx, update, applications); err == nil {
			t.Fatalf("update directory with mode %o accepted", mode)
		}
	}
	if data, err := os.ReadFile(receipt); err != nil || string(data) != "settled" {
		t.Fatal("unrelated receipt changed", err)
	}
}
