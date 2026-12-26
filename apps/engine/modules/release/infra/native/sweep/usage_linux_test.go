package sweep

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWhatThisProcessHoldsIsUsed(t *testing.T) {
	profile, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := filepath.Join(profile, "held")
	file, err := os.Create(at)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if paths, err := used(t.Context(), profile); err != nil || !slices.Contains(paths, at) {
		t.Error(paths, err)
	}
	if paths, err := used(t.Context(), filepath.Join(profile, "other")); err != nil || len(paths) != 0 {
		t.Error("another profile's", paths, err)
	}
}
