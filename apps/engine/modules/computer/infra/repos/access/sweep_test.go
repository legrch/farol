package access

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Opening a store removes the unpublished files of its own writes, and nothing
// that only looks like one.
func TestOpeningRemovesOnlyWhatItsOwnWritesLeft(t *testing.T) {
	f := fixtureState(t)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	nonce := strings.Repeat("a", 32)
	left := []string{}
	for _, prefix := range []string{"access", "transition", "connection-check", "connection-check-history", "stop-prerequisite"} {
		left = append(left, ".computer-"+prefix+"-"+nonce+".tmp", ".computer-"+prefix+"-first.tmp")
	}
	kept := []string{
		".computer-access-" + nonce[1:] + ".tmp",
		// The case rule, on a nonce of its own: a volume may not tell case apart.
		".computer-access-" + strings.Repeat("E", 32) + ".tmp",
		".computer-access-" + nonce,
		".computer-other-" + nonce + ".tmp",
		"computer-access-" + nonce + ".tmp",
		"unknown.tmp",
	}
	write := func(name string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(f.root, name)
		if err := os.WriteFile(path, []byte("{"), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	public := ".computer-access-" + strings.Repeat("b", 32) + ".tmp"
	link := ".computer-access-" + strings.Repeat("c", 32) + ".tmp"
	twice := ".computer-access-" + strings.Repeat("d", 32) + ".tmp"
	folded := map[string]bool{}
	for _, name := range slices.Concat(left, kept, []string{public, link, twice, stateName, lockName}) {
		if folded[strings.ToLower(name)] {
			t.Fatal("two names are one without regard to case:", name)
		}
		folded[strings.ToLower(name)] = true
	}
	for _, name := range slices.Concat(left, kept) {
		write(name, 0600)
	}
	// Of such a name, yet not a private file of the store's own making.
	write(public, 0640)
	if err := os.Symlink(filepath.Join(f.root, stateName), filepath.Join(f.root, link)); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(f.root, "unknown.tmp"), filepath.Join(f.root, twice)); err != nil {
		t.Fatal(err)
	}
	s, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, name := range left {
		if _, err := os.Lstat(filepath.Join(f.root, name)); !os.IsNotExist(err) {
			t.Error("left", name, err)
		}
	}
	for _, name := range append(kept, public, link, twice) {
		if _, err := os.Lstat(filepath.Join(f.root, name)); err != nil {
			t.Error("removed", name, err)
		}
	}
}
