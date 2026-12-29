package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const dead = "0f8fad5b-d9cb-469f-a165-70867728950e"
const another = "7c9e6679-7425-40de-944b-e07fc1f90ae7"

func leave(t *testing.T, path string) {
	t.Helper()
	put(t, path, "fixture")
	old := time.Now().Add(-61 * time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestSweep(t *testing.T) {
	f := fixture(t)
	dir := filepath.Dir(f.path)
	if err := (&File{path: filepath.Join(dir, "missing", "config.toml")}).Sweep(); err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(dir, ".config.toml.")
	for _, name := range []string{prefix + dead + ".tmp.bak", prefix + strings.ToUpper(dead) + ".tmp", prefix + "tmp", filepath.Join(dir, ".other.toml."+dead+".tmp"), f.path + ".owner"} {
		leave(t, name)
	}
	if err := os.Symlink(f.path+".owner", prefix+another+".tmp"); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", backups[0], backups[1]} {
		leave(t, filepath.Join(dir, ".config.toml"+suffix+"."+dead+".tmp"))
	}
	if err := f.Sweep(); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 6 || contents(t, prefix+another+".tmp") != "fixture" {
		t.Fatal(files, err)
	}
}

func TestCleanupContinues(t *testing.T) {
	f := fixture(t)
	put(t, f.path, provider)
	prefix := filepath.Join(filepath.Dir(f.path), ".config.toml.")
	recent := prefix + dead + ".tmp"
	old := prefix + another + ".tmp"
	put(t, recent, "fixture")
	leave(t, old)
	if err := os.Mkdir(f.path+backups[0], 0700); err != nil {
		t.Fatal(err)
	}
	backup := f.path + backups[1]
	put(t, backup, provider)
	run(t, f, "unknown")
	missing(t, old)
	if contents(t, recent) != "fixture" || contents(t, f.path) != "" || strings.Contains(contents(t, backup), "fixture") {
		t.Fatal("missed a copy")
	}
	leave(t, recent)
	if err := os.Remove(f.path + backups[0]); err != nil {
		t.Fatal(err)
	}
	again := run(t, f, "done")
	if again.Block || again.Selection {
		t.Fatal(again)
	}
	missing(t, recent)
}

func TestUnremovableCopy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory mode")
	}
	f := fixture(t)
	dir := filepath.Dir(f.path)
	old := filepath.Join(dir, ".config.toml."+dead+".tmp")
	leave(t, old)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	run(t, f, "unknown")
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	run(t, f, "done")
	missing(t, old)
}

func TestActiveWrite(t *testing.T) {
	f := fixture(t)
	name := filepath.Join(filepath.Dir(f.path), ".config.toml."+dead+".tmp")
	f.writing.Store(name, struct{}{})
	leave(t, name)
	if err := f.Sweep(); err != nil || contents(t, name) != "fixture" {
		t.Fatal(err)
	}
	f.writing.Delete(name)
	if err := f.Sweep(); err != nil {
		t.Fatal(err)
	}
	missing(t, name)
}
