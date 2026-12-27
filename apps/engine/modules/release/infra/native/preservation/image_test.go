//go:build darwin || linux

package preservation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func copyFixtureImage(ctx context.Context, app, parent *os.File, digest string, current func(context.Context) error) error {
	return CopyImage(ctx, app, parent, digest, current, func(saved *os.File) error {
		_, err := saved.Stat()
		return err
	})
}

func TestCopyImage(t *testing.T) {
	t.Run("replacement during acceptance", func(t *testing.T) {
		r, _ := captureFixture(t)
		called := false
		err := CopyImage(t.Context(), r.Application, r.Parent, r.Source.Digest, func(context.Context) error { return nil }, func(saved *os.File) error {
			called = true
			if err := os.Rename(saved.Name(), saved.Name()+"-old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(saved.Name(), 0755); err != nil {
				t.Fatal(err)
			}
			return nil
		})
		if !called || err == nil {
			t.Fatal("accepted a different root", called, err)
		}
	})
	t.Run("copies approved vector", func(t *testing.T) {
		r, _ := captureFixture(t)
		if err := copyFixtureImage(context.Background(), r.Application, r.Parent, r.Source.Digest, func(context.Context) error { return nil }); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(r.Parent.Name(), appName, "Contents", "run"))
		if err != nil || string(b) != "run" {
			t.Fatalf("copy %q: %v", b, err)
		}
	})
	t.Run("digest mismatch", func(t *testing.T) {
		r, _ := captureFixture(t)
		if copyFixtureImage(context.Background(), r.Application, r.Parent, strings.Repeat("0", 64), func(context.Context) error { return nil }) == nil {
			t.Fatal("accepted mismatch")
		}
	})
	t.Run("existing target", func(t *testing.T) {
		r, _ := captureFixture(t)
		if err := os.Mkdir(filepath.Join(r.Parent.Name(), appName), 0700); err != nil {
			t.Fatal(err)
		}
		if copyFixtureImage(context.Background(), r.Application, r.Parent, r.Source.Digest, func(context.Context) error { return nil }) == nil {
			t.Fatal("accepted existing target")
		}
	})
	t.Run("replacement at guard", func(t *testing.T) {
		r, _ := captureFixture(t)
		calls := 0
		e := copyFixtureImage(context.Background(), r.Application, r.Parent, r.Source.Digest, func(context.Context) error {
			calls++
			if calls == 2 {
				if err := os.Rename(r.Parent.Name(), r.Parent.Name()+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(r.Parent.Name(), 0700); err != nil {
					t.Fatal(err)
				}
			}
			return nil
		})
		if e == nil {
			t.Fatal("accepted replacement")
		}
	})
	t.Run("loss after write preserves partial", func(t *testing.T) {
		r, _ := captureFixture(t)
		lost := errors.New("lost")
		e := copyFixtureImage(context.Background(), r.Application, r.Parent, r.Source.Digest, func(context.Context) error {
			entries, _ := os.ReadDir(r.Parent.Name())
			if len(entries) > 0 {
				return lost
			}
			return nil
		})
		if !errors.Is(e, lost) {
			t.Fatalf("error %v", e)
		}
		entries, err := os.ReadDir(r.Parent.Name())
		if err != nil || len(entries) == 0 {
			t.Fatalf("partial missing: %v", err)
		}
	})
	t.Run("guard required", func(t *testing.T) {
		r, _ := captureFixture(t)
		if copyFixtureImage(context.Background(), r.Application, r.Parent, r.Source.Digest, nil) == nil {
			t.Fatal("accepted nil guard")
		}
	})
}
