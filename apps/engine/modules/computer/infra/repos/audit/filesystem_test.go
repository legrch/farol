//go:build darwin || linux

package audit

import (
	"errors"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestAReplacedFileIsPrivateAndWhole(t *testing.T) {
	directory := private(t)
	r := New(directory, audit.Kept, clockAt(start))
	if err := r.prepare(); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"first and longer", "second"} {
		if err := r.replace("side.json", []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	file, info, err := r.open("side.json", os.O_RDONLY)
	if err != nil || info.Size() != 6 {
		t.Fatal(info, err)
	}
	file.Close()
	if err := os.Chmod(r.path("side.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.open("side.json", os.O_RDONLY); !errors.Is(err, errFile) {
		t.Fatal(err)
	}
	if err := os.Symlink("side.json", r.path("link")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.open("link", os.O_RDONLY); err == nil {
		t.Fatal("followed a link")
	}
}
