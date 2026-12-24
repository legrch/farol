package admission

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/pkg/fake"
)

func TestNewTouchesNothingAndRefusesAnUncleanDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "provider-turns")
	clock := fake.Clock{At: time.Unix(1_800_000_000, 0)}
	store, err := New(root, clock)
	if err != nil || store == nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("construction touched the directory", err)
	}
	// A trailing slash would make lstat follow a symbolic link.
	for _, bad := range []string{"", "provider-turns", "./provider-turns", root + "/", root + "/.", root + "/x/.."} {
		if store, err := New(bad, clock); store != nil || !errors.Is(err, ErrOptions) {
			t.Fatal("accepted", bad, err)
		}
	}
	if store, err := New(root, nil); store != nil || !errors.Is(err, ErrOptions) {
		t.Fatal("accepted no clock", err)
	}
}
