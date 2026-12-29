package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	"github.com/legrch/farol/apps/engine/modules/task/domain/config"
)

func fixture(t *testing.T) *File {
	t.Helper()
	return Open(filepath.Join(t.TempDir(), "config.toml"))
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func contents(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func missing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s still present: %v", path, err)
	}
}

func run(t *testing.T, f *File, status string) *app.RollbackResult {
	t.Helper()
	r, err := app.New(f).Rollback(t.Context(), app.RollbackCommand{})
	if err != nil || r.Status != status {
		t.Fatalf("%+v, %v, want %s", r, err, status)
	}
	return r
}

const header = "# BEGIN FAROL MANAGED BLOCK — do not edit by hand"
const footer = "# END FAROL MANAGED BLOCK"
const selected = "# BEGIN FAROL MANAGED MODEL_PROVIDER SELECTION — do not edit by hand" + "\nmodel_provider = \"legacy\"\n" + "# END FAROL MANAGED MODEL_PROVIDER SELECTION"
const provider = header + "\n[model_providers.legacy]\nexperimental_bearer_token = 'fixture'\n" + footer

func TestCurrentBytes(t *testing.T) {
	owner := "[unrelated]\r\nlabel = \"other\"\r\n"
	extra := "[mcp_servers.x]\ncommand = 'y'\n"
	for _, mode := range []os.FileMode{0600, 0640, 0644} {
		f := fixture(t)
		put(t, f.path, selected+"\n"+owner+"\n"+provider+"\n"+extra)
		if err := os.Chmod(f.path, mode); err != nil {
			t.Fatal(err)
		}
		put(t, f.path+backups[0], "tampered")
		put(t, f.path+backups[1], owner+provider)
		put(t, f.path+created, "")
		r := run(t, f, "done")
		if !r.Block || !r.Selection || contents(t, f.path) != owner+extra || contents(t, f.path+backups[0]) != "tampered" || contents(t, f.path+created) != "" {
			t.Fatal(r)
		}
		if got := contents(t, f.path+backups[1]); !strings.HasPrefix(got, owner) || !strings.Contains(got, "<redacted: Farol Model token>") || strings.Contains(got, "fixture") {
			t.Fatal(got)
		}
		for path, want := range map[string]os.FileMode{f.path: mode, f.path + backups[1]: 0600} {
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != want {
				t.Fatal(path, st, err)
			}
		}
		again := run(t, f, "done")
		if again.Block || again.Selection {
			t.Fatal(again)
		}
	}
}

func TestCreated(t *testing.T) {
	for _, text := range []string{provider, selected, selected + "\n" + provider, provider + "\n" + selected} {
		for _, marked := range []bool{false, true} {
			f := fixture(t)
			put(t, f.path, text+"\n")
			if marked {
				put(t, f.path+created, "")
			}
			run(t, f, "done")
			if marked {
				missing(t, f.path)
				missing(t, f.path+created)
			} else if contents(t, f.path) != "" {
				t.Fatal("owner file lost")
			}
		}
	}
	f := fixture(t)
	if r := run(t, f, "done"); r.Block || r.Selection {
		t.Fatal(r)
	}
	missing(t, f.path)
}

func TestUnchanged(t *testing.T) {
	for _, text := range []string{"owner", provider, ""} {
		f := fixture(t)
		put(t, f.path, provider)
		put(t, f.path+created, "")
		before, err := f.Read()
		if err != nil {
			t.Fatal(err)
		}
		put(t, f.path+".other", text)
		if err = os.Rename(f.path+".other", f.path); err != nil {
			t.Fatal(err)
		}
		if err = f.Save(before, text); err == nil || contents(t, f.path) != text {
			t.Fatal("overwrote a replacement", err)
		}
		if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(f.path), "*.tmp")); len(leftovers) > 0 {
			t.Fatal(leftovers)
		}
	}
	f := fixture(t)
	put(t, f.path, provider)
	before, _ := f.Read()
	put(t, f.path, "edited")
	if f.Save(before, "new") == nil || contents(t, f.path) != "edited" {
		t.Fatal("lost edit")
	}
}

func TestLinks(t *testing.T) {
	f := fixture(t)
	victim := f.path + ".owner"
	put(t, victim, provider)
	if err := os.Symlink(victim, f.path); err != nil {
		t.Fatal(err)
	}
	if got := run(t, f, "refused"); got.Code != config.ErrLink.Error() {
		t.Fatal(got)
	}
	if err := os.Rename(f.path, f.path+backups[0]); err != nil {
		t.Fatal(err)
	}
	put(t, f.path, provider)
	run(t, f, "done")
	if contents(t, victim) != provider {
		t.Fatal("changed link target")
	}
	if _, err := os.Readlink(f.path + backups[0]); err != nil {
		t.Fatal(err)
	}
	before, _ := f.Read()
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, f.path); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(f.Save(before, "after"), config.ErrLink) {
		t.Fatal("link swap accepted")
	}
}

func TestNoPartialEdit(t *testing.T) {
	for _, bad := range []string{selected + "\n" + header + "\n", selected + "\n" + provider + "\n" + header, selected + "\n" + provider + "\n" + footer, selected + "\n" + provider + " tail", "x " + selected + "\n" + provider} {
		f := fixture(t)
		put(t, f.path, bad)
		put(t, f.path+backups[0], provider)
		got := run(t, f, "refused")
		if got.Code != config.ErrMalformed.Error() || contents(t, f.path) != bad || contents(t, f.path+backups[0]) != provider {
			t.Fatal(got)
		}
	}
}

func TestBackupAndPermissions(t *testing.T) {
	f := fixture(t)
	put(t, f.path, provider)
	put(t, f.path+backups[0], provider)
	put(t, f.path+backups[1], provider)
	if err := os.Chmod(f.path+backups[0], 0644); err != nil {
		t.Fatal(err)
	}
	run(t, f, "done")
	for _, suffix := range backups {
		if strings.Contains(contents(t, f.path+suffix), "fixture") {
			t.Fatal(suffix)
		}
		info, err := os.Stat(f.path + suffix)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal(info, err)
		}
	}
}

func TestLinksAndTornMarkersLeaveCopies(t *testing.T) {
	f := fixture(t)
	put(t, f.path+backups[0], provider)
	if err := os.Symlink(f.path+backups[0], f.path); err != nil {
		t.Fatal(err)
	}
	if got := run(t, f, "refused"); got.Code != "MODEL_CONFIG_SYMLINK" || contents(t, f.path+backups[0]) != provider {
		t.Fatal(got)
	}
}

func TestProfileAbsentAndNoLinkFallback(t *testing.T) {
	f := fixture(t)
	if err := os.Mkdir(f.path, 0700); err != nil {
		t.Fatal(err)
	}
	if got := run(t, f, "refused"); got.Code != app.Failed {
		t.Fatal(got)
	}
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	put(t, f.path, provider)
	if err := os.Symlink(f.path, f.path+created); err != nil {
		t.Fatal(err)
	}
	if got := run(t, f, "unknown"); got.Code != app.Failed || contents(t, f.path) != provider {
		t.Fatal(got)
	}
}

func TestChangedBackup(t *testing.T) {
	f := fixture(t)
	path := f.path + backups[0]
	put(t, path, provider)
	err := f.Backups(func(string) string { put(t, path, "owner"); return "discarded" })
	if !errors.Is(err, config.ErrChanged) || contents(t, path) != "owner" {
		t.Fatal("changed backup", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatal("stray temporary", entries, err)
	}
}
