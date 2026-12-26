package tree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Measure is the walk of Verify without the identity documents: it needs none,
// and it refuses every other difference.
func TestMeasureReadsTheWholeTreeAndAsksNoIdentity(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	app := filepath.Join(base, "App.app")
	mkdir(t, filepath.Join(app, "Contents"))
	write(t, filepath.Join(app, "Contents", "run"), []byte("run"), 0755)
	want := digest(t, app)
	ctx := context.Background()
	must(t, Measurer{}.Measure(ctx, app, want))
	code(t, Measurer{}.Measure(ctx, app, digest(t, base)), CodeDigest)
	for name, path := range map[string]string{"a relative path": "App.app", "an unclean one": app + "/", "none": ""} {
		t.Run(name, func(t *testing.T) { code(t, Measurer{}.Measure(ctx, path, want), CodeInput) })
	}
	code(t, Measurer{}.Measure(ctx, app, "short"), CodeInput)
	code(t, Measurer{}.Measure(ctx, app+".gone", want), CodeIO)
	linked := filepath.Join(base, "linked")
	must(t, os.Symlink(app, linked))
	code(t, Measurer{}.Measure(ctx, linked, want), CodeIO)
	ended, cancel := context.WithCancel(ctx)
	cancel()
	code(t, Measurer{}.Measure(ended, app, want), CodeCanceled)
	write(t, filepath.Join(app, "Contents", "run"), []byte("ran"), 0755)
	code(t, Measurer{}.Measure(ctx, app, want), CodeDigest)
}

// Held says of every entry which one it measures, and ends where it is told to.
func TestHeldTellsOfEveryEntry(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	app := filepath.Join(base, "App.app")
	mkdir(t, filepath.Join(app, "Contents"))
	write(t, filepath.Join(app, "Contents", "run"), []byte("run"), 0755)
	parent, err := os.Open(base)
	must(t, err)
	defer func() { _ = parent.Close() }()
	held, err := os.Open(app)
	must(t, err)
	defer func() { _ = held.Close() }()
	seen := map[string]uint64{}
	see := func(_ int, path string, inode uint64) error { seen[path] = inode; return nil }
	must(t, Held(t.Context(), parent, held, "App.app", digest(t, app), see))
	if len(seen) != 2 || seen["Contents"] == 0 || seen["Contents/run"] == 0 || seen["Contents"] == seen["Contents/run"] {
		t.Error(seen)
	}
	code(t, Held(t.Context(), parent, held, "App.app", digest(t, base), see), CodeDigest)
	code(t, Held(t.Context(), parent, held, "App.app", digest(t, app), nil), CodeInput)
	ended := errors.New("enough")
	if err := Held(t.Context(), parent, held, "App.app", digest(t, app), func(int, string, uint64) error { return ended }); !errors.Is(err, ended) {
		t.Error(err)
	}
}
