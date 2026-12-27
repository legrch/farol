//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Both descriptors refer to disposable directories. No installed slot or profile is opened.
func vacantDirectories(t *testing.T) (state, update, applications *os.File) {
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
	return open(), open(), open()
}

func TestCheckVacantPreservesExistingIntent(t *testing.T) {
	for _, entry := range []struct {
		name, place string
	}{
		{"ready.json", "update"},
		{"restore-pending.json", "update"},
		{"download-pending.json", "update"},
		{"package-cleanup-pending.json", "update"},
		{".ready-exchange", "update"},
		{".retiring-interrupted", "update"},
		{".retiring-record-", "update"},
		{".retiring-record-unrecognized", "update"},
		{"Farol.app.repair.json", "applications"},
		{".farol-closed-repair.json", "applications"},
		{"installed-replacement.pending", "state"},
	} {
		for _, kind := range []string{"file", "directory", "dangling"} {
			t.Run(entry.name+"/"+kind, func(t *testing.T) {
				state, update, applications := vacantDirectories(t)
				ctx := context.Background()
				if err := checkVacant(ctx, state, update, applications); err != nil {
					t.Fatal(err)
				}
				// Reuse the same descriptors after a successful scan, including at EOF.
				parent := map[string]*os.File{"state": state, "update": update, "applications": applications}[entry.place]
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
				if err := checkVacant(ctx, state, update, applications); err == nil {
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
	state, update, applications := vacantDirectories(t)
	receipt := filepath.Join(update.Name(), "last-update.json")
	if err := os.WriteFile(receipt, []byte("settled"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := checkVacant(ctx, state, update, applications); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := checkVacant(canceled, state, update, applications); err == nil {
		t.Fatal("canceled inspection accepted")
	}
	for _, mode := range []os.FileMode{0750, 0701} {
		if err := os.Chmod(update.Name(), mode); err != nil {
			t.Fatal(err)
		}
		if err := checkVacant(ctx, state, update, applications); err == nil {
			t.Fatalf("update directory with mode %o accepted", mode)
		}
	}
	if data, err := os.ReadFile(receipt); err != nil || string(data) != "settled" {
		t.Fatal("unrelated receipt changed", err)
	}
}
