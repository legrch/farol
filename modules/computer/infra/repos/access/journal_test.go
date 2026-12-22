package access

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestContinuityWALRemovalCorruptionCannotResumeLegacyApproval(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	if _, _, e := f.store.BeginTransition(ctx, transitionIntent); e != nil {
		t.Fatal(e)
	}
	if e := f.store.Close(); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(filepath.Join(f.root, transitionName)); e != nil {
		t.Fatal(e)
	}
	if s, e := Open(f.root, testBinding, f.clock); e == nil {
		s.Close()
		t.Fatal("missing WAL erased fence")
	}
}
