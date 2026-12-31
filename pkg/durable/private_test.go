//go:build darwin || linux

package durable

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

// real is a temporary directory spelled through no link.
func real(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode()
}

// recording is private with every sync noted.
func recording(t *testing.T, path string) []string {
	t.Helper()
	var synced []string
	if err := private(path, func(directory string) error {
		synced = append(synced, directory)
		return Directory(directory)
	}); err != nil {
		t.Fatal(err)
	}
	return synced
}

func TestPrivateMakesAndSyncsTheMissingLevelsOnce(t *testing.T) {
	root := real(t)
	first := filepath.Join(root, "a")
	second := filepath.Join(first, "b")
	third := filepath.Join(second, "c")
	if synced := recording(t, third); !slices.Equal(synced, []string{root, first, second}) {
		t.Fatal(synced)
	}
	for _, level := range []string{first, second, third} {
		if got := mode(t, level); got != os.ModeDir|0o700 {
			t.Fatal(level, got)
		}
	}
	if synced := recording(t, third); len(synced) != 0 {
		t.Fatal("synced again", synced)
	}
	if err := Private(filepath.Join(root, "d")); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateSyncsTheHolderReachedThroughALink(t *testing.T) {
	root := real(t)
	holder, link := filepath.Join(root, "holder"), filepath.Join(root, "link")
	if err := os.Mkdir(holder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(holder, link); err != nil {
		t.Fatal(err)
	}
	if synced := recording(t, filepath.Join(link, "a")); !slices.Equal(synced, []string{holder}) {
		t.Fatal(synced)
	}
}

func TestPrivateAnswersAFailedSync(t *testing.T) {
	broken := errors.New("sync")
	path := filepath.Join(real(t), "a")
	if err := private(path, func(string) error { return broken }); !errors.Is(err, broken) {
		t.Fatal(err)
	}
}

func TestPrivateTightensTheLastLevelOnly(t *testing.T) {
	above := filepath.Join(real(t), "above")
	last := filepath.Join(above, "last")
	if err := os.MkdirAll(last, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, level := range []string{last, above} {
		if err := os.Chmod(level, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if synced := recording(t, last); len(synced) != 0 {
		t.Fatal(synced)
	}
	if mode(t, last) != os.ModeDir|0o700 || mode(t, above) != os.ModeDir|0o755 {
		t.Fatal(mode(t, last), mode(t, above))
	}
}

func TestPrivateRefusesWhatIsNoDirectoryOfThisUser(t *testing.T) {
	root := real(t)
	target, file := filepath.Join(root, "target"), filepath.Join(root, "file")
	link, dangling := filepath.Join(root, "link"), filepath.Join(root, "dangling")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, link, dangling} {
		if err := Private(path); !errors.Is(err, ErrForeign) {
			t.Error(path, err)
		}
	}
	if got := mode(t, target); got != os.ModeDir|0o755 {
		t.Error("the target of the link was changed", got)
	}
	// Under a file there is nothing to judge.
	if err := Private(filepath.Join(file, "a")); errors.Is(err, ErrForeign) || !errors.Is(err, unix.ENOTDIR) {
		t.Error(err)
	}
}

// A directory of the system stands for another user's.
func TestPrivateRefusesAnotherUsersDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root owns the directories of the system")
	}
	before := mode(t, "/usr")
	if err := Private("/usr"); !errors.Is(err, ErrForeign) {
		t.Fatal(err)
	}
	if after := mode(t, "/usr"); after != before {
		t.Fatal(before, after)
	}
}

func TestPrivateJoinsBothFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into any directory")
	}
	closed := filepath.Join(real(t), "closed")
	if err := os.Mkdir(closed, 0o500); err != nil {
		t.Fatal(err)
	}
	err := Private(filepath.Join(closed, "a"))
	// The making was not permitted, and then there was nothing to open.
	if !errors.Is(err, fs.ErrPermission) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestMakeSyncsWhatItMadeAndLeavesTheRest(t *testing.T) {
	root := t.TempDir()
	loose := filepath.Join(root, "loose")
	if err := os.Mkdir(loose, 0o755); err != nil {
		t.Fatal(err)
	}
	var synced []string
	record := func(path string) error {
		synced = append(synced, filepath.Base(path))
		return nil
	}
	if err := missing(filepath.Join(loose, "one", "two"), record); err != nil || !slices.Equal(synced, []string{"loose", "one"}) {
		t.Fatal(err, synced)
	}
	synced = nil
	if err := missing(loose, record); err != nil || synced != nil {
		t.Fatal(err, synced)
	}
	if info, err := os.Stat(loose); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatal(info, err)
	}
	refused := errors.New("refused")
	if err := missing(filepath.Join(loose, "three"), func(string) error { return refused }); !errors.Is(err, ErrUnsynced) || !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if err := Make(filepath.Join(loose, "four")); err != nil {
		t.Fatal(err)
	}
}
