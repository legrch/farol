package disk

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/tests/support/closeprobe"
)

func opened(t *testing.T) *Disk {
	t.Helper()
	d, err := Open(context.Background(), closeprobe.PrivateRoot(t), Native())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	return d
}

func TestBeginMakesOneFirstWriteAndRefusesAnother(t *testing.T) {
	d := opened(t)
	if err := d.begin(StopJournal, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := d.begin(StopJournal, []byte("second")); !errors.Is(err, unix.EEXIST) {
		t.Fatal("a standing journal was begun again", err)
	}
	for name, want := range map[string]string{
		StopJournal.name:    "first",
		StopJournal.witness: StopJournal.payload,
	} {
		if raw, err := os.ReadFile(filepath.Join(d.root, name)); err != nil || string(raw) != want {
			t.Fatal(name, string(raw), err)
		}
	}
	if _, err := os.Lstat(filepath.Join(d.root, StopJournal.first())); !os.IsNotExist(err) {
		t.Fatal("the private name stayed", err)
	}
}
