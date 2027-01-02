package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/config"
)

func TestAccountDirectory(t *testing.T) {
	for path, want := range map[string]bool{
		"/account/.codex":                         true,
		"/dotfiles/Farol Dev copy":                true,
		"/dotfiles/codex-home":                    true,
		"/dotfiles/farol-private/codex-home-copy": true,
		"/alternate/farol-private/codex-home":     false,
		"/Farol DEV/other":                        false,
		"/Farol Preview":                          false,
		"/io.github.legrch.farol/state":           false,
	} {
		if accountDirectory(path) != want {
			t.Errorf("%s: want account=%v", path, want)
		}
	}
}

func TestAccountDestination(t *testing.T) {
	for _, path := range []string{"Farol Dev/other", "Farol Preview", "io.github.legrch.farol/state", "alternate/farol-private/codex-home/nested"} {
		root := t.TempDir()
		target := filepath.Join(root, path)
		if err := os.MkdirAll(target, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, ".codex")); err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(target, "config.toml")
		put(t, name, provider)
		got := run(t, Open(config.Path("preview", root, "/state")), "refused")
		if got.Code != domain.ErrConfigLink.Error() || contents(t, name) != provider {
			t.Fatal(path, got)
		}
	}
}

func TestProfileAtLaunch(t *testing.T) {
	for _, change := range []string{"rename", "link", "absent", "missing home"} {
		t.Run(change, func(t *testing.T) {
			root := t.TempDir()
			profile := filepath.Join(root, "profile")
			path := config.Path("owner-preview", root, filepath.Join(profile, "state"))
			switch change {
			case "absent":
				// The entire profile is missing at startup.
			case "missing home":
				if err := os.Mkdir(profile, 0700); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				put(t, path, provider)
			}
			f := Open(path)
			if change == "absent" || change == "missing home" {
				run(t, f, "done")
			}
			if change == "rename" || change == "link" {
				if err := os.Rename(profile, profile+".old"); err != nil {
					t.Fatal(err)
				}
			}
			if change == "link" {
				if err := os.Symlink(t.TempDir(), profile); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			put(t, path, provider)
			run(t, f, "refused")
			if contents(t, path) != provider {
				t.Fatal("admitted a different profile")
			}
		})
	}
}

func TestChangedAfterLastBackup(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".codex")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	f := Open(filepath.Join(home, "config.toml"))
	backup := f.path + backups[1]
	put(t, backup, provider)
	atPublish(f, func(string) {
		if err := os.Rename(home, home+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(home, 0700); err != nil {
			t.Fatal(err)
		}
		put(t, backup, provider)
	})
	run(t, f, "unknown")
	if contents(t, backup) != provider {
		t.Fatal("modified replacement")
	}
}

func TestAccountFIFO(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".codex")
	if err := unix.Mkfifo(home, 0600); err != nil {
		t.Fatal(err)
	}
	var s *modelsvc.Service
	ctx := t.Context()
	done := make(chan *modelsvc.RollbackResult, 1)
	go func() {
		s = modelsvc.New(Open(config.Path("preview", root, "/state")))
		r, _ := s.Rollback(ctx, modelsvc.RollbackCommand{})
		done <- r
	}()
	select {
	case r := <-done:
		if r == nil || r.Status != "refused" {
			t.Fatal(r)
		}
	case <-time.After(2 * time.Second):
		// Release a blocking reader on the regressed implementation.
		if fd, err := unix.Open(home, unix.O_WRONLY|unix.O_NONBLOCK, 0); err == nil {
			unix.Close(fd)
		}
		t.Fatal("blocked on FIFO")
	}
	if err := os.Remove(home); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Rollback(ctx, modelsvc.RollbackCommand{}); err != nil || got.Status != "done" {
		t.Fatal("busy slot held", got, err)
	}
}
