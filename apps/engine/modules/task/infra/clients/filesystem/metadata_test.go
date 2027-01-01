//go:build darwin || linux

package filesystem

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestMetadataRefusesALinkInThePath(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	info, native, err := Metadata(file)
	if err != nil || info.Size() != 4 || native.Size != info.Size() {
		t.Fatal(info, native, err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(base, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, filepath.Join(link, "file")} {
		if _, _, err := Metadata(path); !errors.Is(err, domain.ErrIdentity) {
			t.Fatal(path, err)
		}
	}
}
