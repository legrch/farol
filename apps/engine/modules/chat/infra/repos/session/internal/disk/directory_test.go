//go:build darwin || linux

package disk

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestDirectoryIsPrivate(t *testing.T) {
	base := root(t)
	mode := func(path string) os.FileMode { return must(os.Lstat(path))(t).Mode().Perm() }
	made := filepath.Join(base, "a", "b")
	check(t, Over(Direct).Directory(made))
	if mode(made) != 0o700 || mode(filepath.Dir(made)) != 0o700 {
		t.Errorf("made %v %v", mode(made), mode(filepath.Dir(made)))
	}
	check(t, os.Chmod(made, 0o755))
	check(t, Over(Direct).Directory(made))
	if mode(made) != 0o700 {
		t.Errorf("repaired %v", mode(made))
	}
	link := filepath.Join(base, "link")
	check(t, os.Symlink(made, link))
	file := filepath.Join(base, "file")
	put(t, file, "x", 0o600)
	for path, code := range map[string]string{
		link:                     unsafeDirectory,
		file:                     unsafeDirectory,
		filepath.Join(file, "c"): writeRefused,
	} {
		err := Over(Direct).Directory(path)
		if err == nil || err.Error() != code || failure.Of(err) != failure.Refused {
			t.Errorf("%s: %v want %s", path, err, code)
		}
	}
}
