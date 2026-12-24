package custody

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

const first, second = "fixture-runtime-key-first-000000", "fixture-runtime-key-second-00000"

func open(t *testing.T) (*File, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "private", "secure-mcp-connector")
	file, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return file, root
}

func holds(t *testing.T, root, want string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "control-plane-api-key"))
	if err != nil || string(raw) != want {
		t.Fatal("the key file does not hold the expected key", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatal("a temporary was left", entries, err)
	}
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestTheKeyFileIsPrivateAndNamed(t *testing.T) {
	file, root := open(t)
	if stored, err := file.Stored(); err != nil || stored {
		t.Fatal("no key yet", err)
	}
	if _, stored, err := file.Digest(); err != nil || stored {
		t.Fatal("no digest yet", err)
	}
	if _, err := file.Reference(); !errors.Is(err, errMissing) {
		t.Fatal(err)
	}
	for _, key := range []string{first, second} {
		if err := file.Store(connector.NewSecret(key)); err != nil {
			t.Fatal(err)
		}
		holds(t, root, key)
		digest, stored, err := file.Digest()
		if err != nil || !stored || digest != connector.NewSecret(key).Digest() {
			t.Fatal("the digest is of the saved key", err)
		}
	}
	if mode(t, root) != 0o700 || mode(t, filepath.Join(root, "control-plane-api-key")) != 0o600 {
		t.Fatal("modes")
	}
	if reference, err := file.Reference(); err != nil || reference != "file:"+filepath.Join(root, "control-plane-api-key") {
		t.Fatal(reference, err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if stored, err := file.Stored(); err != nil || !stored || mode(t, root) != 0o700 {
		t.Fatal("an open folder is closed again", err)
	}
	if _, err := Open("relative"); !errors.Is(err, errRoot) {
		t.Fatal(err)
	}
}

func TestAFailureBeforeTheRenameKeepsTheKey(t *testing.T) {
	file, root := open(t)
	if err := file.Store(connector.NewSecret(first)); err != nil {
		t.Fatal(err)
	}
	var temporary string
	file.commit = func() error {
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.Name() != name {
				temporary = entry.Name()
			}
		}
		return errors.New("disk full")
	}
	err := file.Store(connector.NewSecret(second))
	if !errors.Is(err, repo.CredentialKept) || strings.Contains(err.Error(), "fixture-runtime") {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\.control-plane-api-key\.[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.tmp$`).MatchString(temporary) {
		t.Fatal("temporary name", temporary)
	}
	holds(t, root, first)
	if err := file.Store(connector.NewSecret("short")); !errors.Is(err, repo.CredentialKept) || !errors.Is(err, errInvalid) {
		t.Fatal(err)
	}
	holds(t, root, first)
}

// left puts what a Store that was killed before its rename leaves.
func left(t *testing.T, root, id string) string {
	t.Helper()
	path := filepath.Join(root, ".control-plane-api-key."+id+".tmp")
	if err := os.WriteFile(path, []byte(second), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const died, diedToo = "0f8fad5b-d9cb-469f-a165-70867728950e", "7c9e6679-7425-40de-944b-e07fc1f90ae7"

func TestTheCopiesOfAStoreThatDiedAreRemoved(t *testing.T) {
	for label, look := range map[string]func(*File) error{
		"by a look":    (*File).Sweep,
		"by a new key": func(file *File) error { return file.Store(connector.NewSecret(first)) },
		"kept key": func(file *File) error {
			file.commit = func() error { return errors.New("full") }
			_ = file.Store(connector.NewSecret(second))
			return nil
		},
	} {
		t.Run(label, func(t *testing.T) {
			file, root := open(t)
			if err := file.Store(connector.NewSecret(first)); err != nil {
				t.Fatal(err)
			}
			left(t, root, died)
			left(t, root, diedToo)
			synced := 0
			file.synced = func(string) error { synced++; return nil }
			if err := look(file); err != nil || synced == 0 {
				t.Fatal(err, synced)
			}
			holds(t, root, first)
		})
	}
	file, _ := open(t)
	if err := file.Sweep(); err != nil {
		t.Fatal("a folder without a key", err)
	}
}

// Whatever only looks like such a copy is somebody else's.
func TestOnlyTheOwnTemporariesAreRemoved(t *testing.T) {
	file, root := open(t)
	if err := file.Store(connector.NewSecret(first)); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(root), "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := ".control-plane-api-key." + died + ".tmp"
	if err := os.Symlink(outside, filepath.Join(root, link)); err != nil {
		t.Fatal(err)
	}
	folder := ".control-plane-api-key." + diedToo + ".tmp"
	if err := os.Mkdir(filepath.Join(root, folder), 0o700); err != nil {
		t.Fatal(err)
	}
	kept := []string{link, folder, "control-plane-api-key", "control-plane-api-key." + died + ".tmp", ".control-plane-api-key.tmp",
		".control-plane-api-key." + strings.ToUpper(died) + ".tmp", ".control-plane-api-key." + died + ".tmp.bak", ".other." + died + ".tmp",
		".control-plane-api-key." + strings.Replace(died, "-469f", "-169f", 1) + ".tmp"}
	for _, other := range kept[3:] {
		if err := os.WriteFile(filepath.Join(root, other), []byte("other"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.Sweep(); err != nil {
		t.Fatal(err)
	}
	for _, other := range kept {
		if _, err := os.Lstat(filepath.Join(root, other)); err != nil {
			t.Error("removed", other)
		}
	}
	if raw, err := os.ReadFile(outside); err != nil || string(raw) != "outside" {
		t.Fatal(string(raw), err)
	}
}

func TestACopyThatStaysIsSaid(t *testing.T) {
	file, root := open(t)
	if err := file.Store(connector.NewSecret(first)); err != nil {
		t.Fatal(err)
	}
	copied := left(t, root, died)
	file.synced = func(string) error { return errors.New("the folder was not synced") }
	if err := file.Sweep(); err == nil {
		t.Fatal("a removal that may not last")
	}
	if os.Geteuid() == 0 {
		t.Skip("root removes a file from any folder")
	}
	left(t, root, died)
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0o700)
	err := file.Sweep()
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	quiet(t, err, root)
	if _, err := os.Lstat(copied); err != nil {
		t.Fatal(err)
	}
}

func TestAFailureFromTheRenameOnIsNotAKeptKey(t *testing.T) {
	file, root := open(t)
	if err := file.Store(connector.NewSecret(first)); err != nil {
		t.Fatal(err)
	}
	file.synced = func(string) error { return errors.New("the folder was not synced") }
	err := file.Store(connector.NewSecret(second))
	if err == nil || errors.Is(err, repo.CredentialKept) {
		t.Fatal("a failed folder sync leaves the outcome unknown", err)
	}
	holds(t, root, second)
}

func TestAnUnsafeKeyFileOrFolderRefuses(t *testing.T) {
	for label, spoil := range map[string]func(target string) error{
		"mode": func(target string) error { return os.Chmod(target, 0o640) },
		"link": func(target string) error { return os.Link(target, target+".other") },
		"symlink": func(target string) error {
			if err := os.Rename(target, target+".other"); err != nil {
				return err
			}
			return os.Symlink(target+".other", target)
		},
		"directory": func(target string) error {
			if err := os.Remove(target); err != nil {
				return err
			}
			return os.Mkdir(target, 0o700)
		},
	} {
		file, root := open(t)
		if err := file.Store(connector.NewSecret(first)); err != nil {
			t.Fatal(err)
		}
		if err := spoil(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
		if _, err := file.Stored(); !errors.Is(err, errUnsafe) {
			t.Error(label, "stored", err)
		}
		if _, _, err := file.Digest(); !errors.Is(err, errUnsafe) {
			t.Error(label, "digest", err)
		}
		if err := file.Store(connector.NewSecret(second)); !errors.Is(err, repo.CredentialKept) || !errors.Is(err, errUnsafe) {
			t.Error(label, "store", err)
		}
	}
	file, root := open(t)
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(root), root); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Stored(); !errors.Is(err, errUnsafe) {
		t.Error("a linked folder", err)
	}
}

func TestAnOverlongKeyFileIsUnsafeToRead(t *testing.T) {
	file, root := open(t)
	if err := file.Store(connector.NewSecret(first)); err != nil {
		t.Fatal(err)
	}
	for length, want := range map[int]error{512: nil, 513: errUnsafe} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(strings.Repeat("k", length)), 0o600); err != nil {
			t.Fatal(err)
		}
		digest, stored, err := file.Digest()
		if !errors.Is(err, want) || stored != (want == nil) || (digest == "") == stored {
			t.Error(length, "bytes", stored, err)
		}
	}
}

// quiet asserts an error which names neither the folder nor the key.
func quiet(t *testing.T, err error, root string) {
	t.Helper()
	if err == nil || strings.Contains(err.Error(), root) || strings.Contains(err.Error(), "fixture-runtime") {
		t.Fatal(err)
	}
}

// A key file which cannot be opened is not an absent key and not a saved one.
func TestAKeyThatCannotBeOpenedIsAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a file of any mode")
	}
	file, root := open(t)
	if err := file.Store(connector.NewSecret(first)); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(root, "control-plane-api-key")
	for _, mode := range []os.FileMode{0o000, 0o200} {
		if err := os.Chmod(saved, mode); err != nil {
			t.Fatal(err)
		}
		stored, err := file.Stored()
		if stored || !errors.Is(err, fs.ErrPermission) {
			t.Fatal(mode, stored, err)
		}
		quiet(t, err, root)
		reference, err := file.Reference()
		if reference != "" || errors.Is(err, errMissing) {
			t.Fatal(mode, reference, err)
		}
		quiet(t, err, root)
	}
}

// What was opened has to be the private file, whatever stood there a moment ago.
func TestTheOpenedKeyFileIsCheckedAgain(t *testing.T) {
	for label, row := range map[string]struct {
		change func(saved string) error
		want   error
	}{
		"opened to others":    {func(saved string) error { return os.Chmod(saved, 0o640) }, errUnsafe},
		"given a second name": {func(saved string) error { return os.Link(saved, saved+".other") }, errUnsafe},
		"made a folder": {func(saved string) error {
			return errors.Join(os.Remove(saved), os.Mkdir(saved, 0o700))
		}, errUnsafe},
		"removed": {os.Remove, nil},
	} {
		file, root := open(t)
		if err := file.Store(connector.NewSecret(first)); err != nil {
			t.Fatal(err)
		}
		file.looked = func() {
			if err := row.change(filepath.Join(root, "control-plane-api-key")); err != nil {
				t.Fatal(err)
			}
		}
		if stored, err := file.Stored(); stored || !errors.Is(err, row.want) {
			t.Fatal(label, stored, err)
		}
	}
}
