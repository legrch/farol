package disk

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestTheLockKeepsTheMarkOfATransitionJournal(t *testing.T) {
	d := opened(t)
	if raw, err := d.ReadJournal(); raw != nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read an absent journal", err)
	}
	if marked, err := d.JournalMarked(); err != nil || marked {
		t.Fatal("marked before any mark", err)
	}
	for range 2 {
		if err := d.MarkJournal(); err != nil {
			t.Fatal(err)
		}
	}
	if marked, err := d.JournalMarked(); err != nil || !marked {
		t.Fatal("lost the mark", err)
	}
	if raw, err := os.ReadFile(filepath.Join(d.root, LockName)); err != nil || string(raw) != journalMarker {
		t.Fatal("stored mark", string(raw), err)
	}
}
