package folder

import (
	"os"
	"path/filepath"
	"testing"
)

func TestALinkIsFollowedToItsTarget(t *testing.T) {
	base, err := canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder, link := filepath.Join(base, "folder"), filepath.Join(base, "link")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(folder, link); err != nil {
		t.Fatal(err)
	}
	if found, err := canonical(link); err != nil || found != folder {
		t.Fatal(found, err)
	}
}
