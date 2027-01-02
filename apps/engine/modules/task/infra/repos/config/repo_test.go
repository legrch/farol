package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/config"
)

func fixture(t *testing.T) *Repo {
	t.Helper()
	f := Open(filepath.Join(t.TempDir(), "config.toml"))
	t.Cleanup(f.Close)
	return f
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

func run(t *testing.T, f *Repo, status string) *modelsvc.RollbackModelResult {
	t.Helper()
	r, err := modelsvc.New(f).RollbackModel(t.Context())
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
		for path, want := range map[string]os.FileMode{
			f.path:              mode,
			f.path + backups[1]: 0600,
		} {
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
		before, err := f.ReadConfig()
		if err != nil {
			t.Fatal(err)
		}
		put(t, f.path+".other", text)
		if err = os.Rename(f.path+".other", f.path); err != nil {
			t.Fatal(err)
		}
		if err = f.SaveConfig(repoport.SaveConfigParams{
			Before: before,
			Text:   text,
		}); err == nil || contents(t, f.path) != text {
			t.Fatal("overwrote a replacement", err)
		}
		if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(f.path), "*.tmp")); len(leftovers) > 0 {
			t.Fatal(leftovers)
		}
	}
	f := fixture(t)
	put(t, f.path, provider)
	before, _ := f.ReadConfig()
	put(t, f.path, "edited")
	if f.SaveConfig(repoport.SaveConfigParams{
		Before: before,
		Text:   "new",
	}) == nil || contents(t, f.path) != "edited" {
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
	if got := run(t, f, "refused"); got.Code != domain.ErrConfigLink.Error() {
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
	before, _ := f.ReadConfig()
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, f.path); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(f.SaveConfig(repoport.SaveConfigParams{
		Before: before,
		Text:   "after",
	}), domain.ErrConfigLink) {
		t.Fatal("link swap accepted")
	}
}

func TestNoPartialEdit(t *testing.T) {
	for _, bad := range []string{selected + "\n" + header + "\n", selected + "\n" + provider + "\n" + header, selected + "\n" + provider + "\n" + footer, selected + "\n" + provider + " tail", "x " + selected + "\n" + provider} {
		f := fixture(t)
		put(t, f.path, bad)
		put(t, f.path+backups[0], provider)
		got := run(t, f, "refused")
		if got.Code != domain.ErrConfigMalformed.Error() || contents(t, f.path) != bad || contents(t, f.path+backups[0]) != provider {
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
	if got := run(t, f, "refused"); got.Code != "MODEL_CONFIG_ROLLBACK_FAILED" {
		t.Fatal(got)
	}
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	put(t, f.path, provider)
	if err := os.Symlink(f.path, f.path+created); err != nil {
		t.Fatal(err)
	}
	if got := run(t, f, "unknown"); got.Code != "MODEL_CONFIG_ROLLBACK_UNKNOWN" || contents(t, f.path) != provider {
		t.Fatal(got)
	}
}

func TestChangedBackup(t *testing.T) {
	f := fixture(t)
	path := f.path + backups[0]
	put(t, path, provider)
	err := f.CleanBackups(func(string) (string, error) { put(t, path, "owner"); return "discarded", nil })
	if !errors.Is(err, domain.ErrConfigChanged) || contents(t, path) != "owner" {
		t.Fatal("changed backup", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatal("stray temporary", entries, err)
	}
}

func TestBackupMarkers(t *testing.T) {
	for _, bad := range []string{header, provider + "\n" + footer, provider + "\n" + provider,
		header + "\n" + strings.Replace(selected, "\n", "\n"+footer+"\n", 1),
		header + "\nvalue = '''open\n" + footer} {
		for i, suffix := range backups {
			f := fixture(t)
			put(t, f.path+suffix, bad)
			good := f.path + backups[1-i]
			put(t, good, provider)
			run(t, f, "unknown")
			if contents(t, f.path+suffix) != bad || strings.Contains(contents(t, good), "fixture") {
				t.Fatal("ambiguous backup changed or peer skipped", suffix)
			}
		}
	}
}

func TestHexKeys(t *testing.T) {
	const escaped = `"experimental\x5fbearer_token"`
	for _, assignment := range []string{escaped + " = 'fixture'", "p." + escaped + " = 'fixture'", "p = { " + escaped + " = 'fixture' }"} {
		f := fixture(t)
		for _, suffix := range backups {
			put(t, f.path+suffix, header+"\n"+assignment+"\n"+footer)
		}
		run(t, f, "done")
		for _, suffix := range backups {
			if got := contents(t, f.path+suffix); strings.Contains(got, "fixture") || !strings.Contains(got, "redacted") {
				t.Fatal(got)
			}
		}
	}
}

func TestPrivateLinks(t *testing.T) {
	for _, build := range []string{"dev", "owner-preview"} {
		for _, part := range []string{"private", "home", "file"} {
			root := t.TempDir()
			home := filepath.Join(root, ".codex")
			if err := os.Mkdir(home, 0700); err != nil {
				t.Fatal(err)
			}
			account := filepath.Join(home, "config.toml")
			put(t, account, provider)
			put(t, account+backups[0], provider)
			path := config.Path(build, root, filepath.Join(root, "state"))
			if part == "file" {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
			}
			f := Open(path)
			run(t, f, "done")
			private := filepath.Dir(filepath.Dir(f.path))
			var link, target string
			switch part {
			case "private":
				link, target = private, root
				if err := os.Symlink(home, filepath.Join(root, filepath.Base(filepath.Dir(f.path)))); err != nil {
					t.Fatal(err)
				}
			case "home":
				link, target = filepath.Dir(f.path), home
			case "file":
				link, target = f.path, account
			}
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			if got := run(t, f, "refused"); got.Code != domain.ErrConfigLink.Error() || contents(t, account) != provider || contents(t, account+backups[0]) != provider {
				t.Fatal(build, part, got)
			}
		}
	}
}

func TestAccountLink(t *testing.T) {
	root := t.TempDir()
	dotfiles := t.TempDir()
	if err := os.Symlink(dotfiles, filepath.Join(root, ".codex")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dotfiles, "config.toml")
	put(t, target, provider)
	run(t, Open(config.Path("preview", root, "/state")), "done")
	if contents(t, target) != "" {
		t.Fatal("account link skipped")
	}
}

func TestPinnedDirectory(t *testing.T) {
	root := t.TempDir()
	path := config.Path("dev", root, filepath.Join(root, "state"))
	home := filepath.Dir(path)
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	f := Open(path)
	put(t, f.path, provider)
	put(t, f.path+backups[0], provider)
	owner := t.TempDir()
	account := filepath.Join(owner, filepath.Base(f.path))
	put(t, account, provider)
	put(t, account+backups[0], provider)
	legacy := filepath.Join(owner, "."+filepath.Base(f.path)+"."+dead+".tmp")
	leave(t, legacy)
	atPublish(f, func(name string) {
		if name == filepath.Base(f.path) {
			if err := os.Rename(home, home+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(owner, home); err != nil {
				t.Fatal(err)
			}
		}
	})
	run(t, f, "unknown")
	if contents(t, account) != provider || contents(t, account+backups[0]) != provider || contents(t, legacy) != "fixture" {
		t.Fatal("followed a replaced ancestor")
	}
}

// Interpose after the final read, immediately before the real syscall.
func atPublish(f *Repo, visit func(string)) {
	exchange, move := f.exchange, f.move
	f.exchange = func(from int, name string, to int, target string) error {
		visit(target)
		return exchange(from, name, to, target)
	}
	f.move = func(from int, name string, to int, target string) error {
		visit(name)
		return move(from, name, to, target)
	}
}

func TestUncertainExchangeKeepsBothEdits(t *testing.T) {
	f := fixture(t)
	put(t, f.path, provider)
	put(t, f.path+".one", "first edit")
	put(t, f.path+".two", "second edit")
	exchange := f.exchange
	calls := 0
	f.exchange = func(from int, name string, to int, target string) error {
		calls++
		if err := os.Rename(f.path+".one", f.path); err != nil {
			t.Fatal(err)
		}
		if err := exchange(from, name, to, target); err != nil {
			t.Fatal(err)
		}
		return os.Rename(f.path+".two", f.path)
	}
	run(t, f, "unknown")
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(f.path), "*.stage", "new"))
	if err != nil || len(paths) != 1 || calls != 1 || contents(t, f.path) != "second edit" || contents(t, paths[0]) != "first edit" {
		t.Fatal("uncertain exchange discarded an edit", paths, err)
	}
}

func TestUncertainRemovalNeverReplacesANewName(t *testing.T) {
	f := fixture(t)
	put(t, f.path, provider)
	put(t, f.path+created, "")
	put(t, f.path+".next", "replacement")
	move := f.move
	f.move = func(from int, name string, to int, target string) error {
		if err := os.Rename(f.path+".next", f.path); err != nil {
			t.Fatal(err)
		}
		if err := move(from, name, to, target); err != nil {
			t.Fatal(err)
		}
		put(t, f.path, "new file")
		return nil
	}
	run(t, f, "unknown")
	staged, err := filepath.Glob(filepath.Join(filepath.Dir(f.path), "*.stage", filepath.Base(f.path)))
	if err != nil || len(staged) != 1 || contents(t, f.path) != "new file" || contents(t, staged[0]) != "replacement" {
		t.Fatal(staged, err)
	}
}

func TestChangedBeforeSave(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".codex")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	f := Open(filepath.Join(home, "config.toml"))
	defer f.Close()
	put(t, f.path, provider)
	before, err := f.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(home, home+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	put(t, f.path, "replacement")
	if err := f.SaveConfig(repoport.SaveConfigParams{
		Before: before,
		Text:   "",
	}); !errors.Is(err, domain.ErrConfigChanged) {
		t.Fatal(err)
	}
	if contents(t, filepath.Join(home+".old", "config.toml")) != provider || contents(t, f.path) != "replacement" {
		t.Fatal("wrote to a detached or replacement directory")
	}
}

func TestReadIsBounded(t *testing.T) {
	f := fixture(t)
	put(t, f.path, strings.Repeat("#", maxBytes))
	if got, err := f.ReadConfig(); err != nil || len(got.Text) != maxBytes {
		t.Fatal(len(got.Text), err)
	}
	put(t, f.path, strings.Repeat("#", maxBytes+1))
	if got, err := f.ReadConfig(); !errors.Is(err, os.ErrInvalid) || got.Text != "" {
		t.Fatal(len(got.Text), err)
	}
}

func TestFailedSyncLeavesTheChange(t *testing.T) {
	f := fixture(t)
	put(t, f.path, provider)
	before, err := f.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	failed := errors.New("sync failed")
	synced := 0
	f.sync = func(*os.File) error {
		synced++
		return failed
	}
	if err := f.SaveConfig(repoport.SaveConfigParams{
		Before: before,
		Text:   "new",
	}); !errors.Is(err, failed) || synced != 1 || contents(t, f.path) != "new" {
		t.Fatal(synced, err)
	}
	put(t, f.path+created, "")
	if before, err = f.ReadConfig(); err != nil {
		t.Fatal(err)
	}
	if err := f.SaveConfig(repoport.SaveConfigParams{
		Before: before,
		Text:   "",
	}); !errors.Is(err, failed) || synced != 2 {
		t.Fatal(synced, err)
	}
	missing(t, f.path)
	missing(t, f.path+created)
	// Nothing is left to change, and the last change is still not known to last.
	f.Close()
	if err := f.SweepConfig(); !errors.Is(err, failed) || synced != 3 {
		t.Fatal(synced, err)
	}
	failed = nil
	for range 2 {
		if err := f.SweepConfig(); err != nil || synced != 4 {
			t.Fatal(synced, err)
		}
	}
}
