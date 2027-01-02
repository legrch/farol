package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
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
	if err := Open(filepath.Join(dir, "missing", "config.toml")).Sweep(); err != nil {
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

func TestInterruptedStage(t *testing.T) {
	for _, suffix := range []string{"", backups[0], backups[1]} {
		f := fixture(t)
		dir := filepath.Dir(f.path)
		stage := filepath.Join(dir, ".config.toml"+suffix+"."+dead+".stage")
		if err := os.Mkdir(stage, 0700); err != nil {
			t.Fatal(err)
		}
		saved := filepath.Join(stage, "new")
		put(t, saved, provider)
		put(t, f.path, "owner")
		put(t, f.path+backups[0], provider)
		put(t, f.path+backups[1], provider)
		old := filepath.Join(dir, ".config.toml."+another+".tmp")
		leave(t, old)
		calls := 0
		atPublish(f, func(string) { calls++ })
		service := modelsvc.New(f)
		for range 2 {
			got, err := service.Rollback(t.Context(), modelsvc.RollbackCommand{})
			if err != nil || got.Status != "unknown" || got.Code != "MODEL_CONFIG_ROLLBACK_UNKNOWN" || got.Block || got.Selection {
				t.Fatal(suffix, got, err)
			}
			if contents(t, saved) != provider || contents(t, f.path) != "owner" {
				t.Fatal(suffix, got, err)
			}
			missing(t, old)
			for _, backup := range backups {
				if strings.Contains(contents(t, f.path+backup), "fixture") {
					t.Fatal("unclean backup", backup)
				}
			}
			// Only the stale temporary and the two public backups need a write, once each.
			if calls != 3 {
				t.Fatal("unexpected publication count", calls)
			}
		}
	}
}

func TestEmptyStages(t *testing.T) {
	f := fixture(t)
	prefix := filepath.Join(filepath.Dir(f.path), ".config.toml.")
	for _, name := range []string{dead + ".stage", another + ".stage.bak", strings.ToUpper(another) + ".stage"} {
		if err := os.Mkdir(prefix+name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	run(t, f, "done")
	missing(t, prefix+dead+".stage")
	unsafe := filepath.Join(filepath.Dir(f.path), ".config.toml"+backups[0]+"."+dead+".stage")
	if err := os.Mkdir(unsafe, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafe, 0755); err != nil {
		t.Fatal(err)
	}
	run(t, f, "unknown")
	if _, err := os.Stat(unsafe); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafe, 0700); err != nil {
		t.Fatal(err)
	}
	run(t, f, "done")
	missing(t, unsafe)
	target := t.TempDir()
	if err := os.Symlink(target, prefix+dead+".stage"); err != nil {
		t.Fatal(err)
	}
	run(t, f, "unknown")
	if got, err := os.Readlink(prefix + dead + ".stage"); err != nil || got != target {
		t.Fatal(got, err)
	}
	for _, path := range []string{target, prefix + another + ".stage.bak", prefix + strings.ToUpper(another) + ".stage"} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
}
