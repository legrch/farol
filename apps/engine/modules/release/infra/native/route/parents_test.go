package route

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestParentsBeforePreparation(t *testing.T) {
	f := newFixture(t)
	must(t, os.Remove(f.operation))
	until := time.Now().Add(time.Minute)
	ctx := t.Context()
	_, err := openExisting(ctx, "/home", operationID, "legacy", until, f.fs)
	classified(t, err, CodeMissing, true)
	_, err = openExisting(ctx, "/home", "", "legacy", until, f.fs)
	classified(t, err, CodeInvalid, false)
	var saved Parents
	must(t, withParents(ctx, "/home", "legacy", until, f.fs, func(active context.Context, p Parents) error {
		saved = p
		if d, ok := active.Deadline(); !ok || !d.Equal(until) || p.SharedParent {
			t.Fatal("changed bound or location")
		}
		for _, pair := range []struct {
			file *os.File
			id   Identity
			path string
		}{
			{p.Home, p.HomeIdentity, f.home}, {p.State, p.StateIdentity, f.state},
			{p.Update, p.UpdateIdentity, f.update}, {p.Applications, p.ApplicationsIdentity, f.home + "/Applications"},
		} {
			var st unix.Stat_t
			must(t, unix.Fstat(int(pair.file.Fd()), &st))
			held, e := pair.file.Stat()
			must(t, e)
			named, e := os.Lstat(pair.path)
			must(t, e)
			if metadata(st).identity() != pair.id || !os.SameFile(held, named) {
				t.Fatal("wrong borrowed directory")
			}
		}
		// The operation can be created by preparation under this borrow.
		must(t, os.Mkdir(f.operation, 0700))
		return p.Reverify(active)
	}))
	classified(t, saved.Reverify(ctx), CodeBorrow, false)
	for _, f := range []*os.File{saved.Home, saved.Applications, saved.State, saved.Update} {
		if _, err := f.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("borrow escaped: %v", err)
		}
	}
	must(t, f.open(t).Verify(ctx))
}

func TestParentsRefuseChangedNamesDuringBorrow(t *testing.T) {
	for _, name := range []string{"home", "state", "update", "apps"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			path := map[string]string{"home": f.home, "state": f.state, "update": f.update, "apps": f.home + "/Applications"}[name]
			err := withParents(t.Context(), "/home", "legacy", time.Now().Add(time.Minute), f.fs, func(ctx context.Context, p Parents) error {
				must(t, os.Rename(path, path+".held"))
				must(t, os.Mkdir(path, 0700))
				classified(t, p.Reverify(ctx), CodeChanged, false)
				return nil // the outer walk must independently report the change
			})
			classified(t, err, CodeChanged, false)
		})
	}
}

func TestParentsKeepOriginalCancellationAndCleanup(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var borrowed *os.File
	fault := errors.New("close failed")
	f.fs.close = func(file *os.File) error {
		err := file.Close()
		if file == borrowed {
			return errors.Join(err, fault)
		}
		return err
	}
	err := withParents(ctx, "/home", "legacy", time.Now().Add(time.Minute), f.fs, func(_ context.Context, p Parents) error {
		borrowed = p.State
		cancel()
		if !errors.Is(p.Reverify(context.Background()), context.Canceled) {
			t.Fatal("a fresh context renewed the original borrow")
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || !errors.Is(err, fault) {
		t.Fatalf("lost cancellation or cleanup: %v", err)
	}
}

func TestParentsRejectInvalidInputBeforeBorrow(t *testing.T) {
	no := func(context.Context, Parents) error { t.Fatal("unexpected borrow"); return nil }
	until := time.Now().Add(time.Minute)
	classified(t, WithParents(t.Context(), "/home", "legacy", until, nil), CodeDependency, true)
	classified(t, WithParents(t.Context(), "/home", "", until, no), CodeInvalid, false)
	classified(t, WithParents(t.Context(), "/home/..", "legacy", until, no), CodeInvalid, false)
	classified(t, WithParents(t.Context(), "/home", "legacy", time.Time{}, no), CodeInvalid, false)
	classified(t, WithParents(nil, "/home", "legacy", until, no), CodeDependency, true)
	classified(t, WithParents(lagging(time.Now().Add(-time.Second)), "/home", "legacy", until, no), CodeContext, false)
}
