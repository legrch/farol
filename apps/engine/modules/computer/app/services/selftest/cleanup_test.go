package selftest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestCleanupRunsOnceAndReleasesTheFenceOnlyWhenCompleted(t *testing.T) {
	for _, completed := range []bool{false, true} {
		h := newHarness(t, context.Background())
		var log []string
		run := h.created(t, custodyDouble{"directory", &log})
		if out, err := h.v.BeginCleanup(context.Background(), BeginCleanupCommand{Run: run, Generation: 2}); out != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("cleanup under another generation")
		}
		cleanup, err := h.v.BeginCleanup(context.Background(), BeginCleanupCommand{Run: run, Generation: 1})
		if err != nil || cleanup.Owner != h.owner || cleanup.Directory == nil || cleanup.Identity != identity || cleanup.HasFile {
			t.Fatal("cleanup refused", err)
		}
		if h.owns(run) {
			t.Fatal("cleaning run owns admission")
		}
		cleanup.Finish(completed)
		select {
		case <-run.Released():
			if !completed {
				t.Fatal("incomplete cleanup released the fence")
			}
		default:
			if completed {
				t.Fatal("completed cleanup kept the fence")
			}
		}
		if again, err := h.v.BeginCleanup(context.Background(), BeginCleanupCommand{Run: run, Generation: 1}); again != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("cleanup retried")
		}
	}
}

func TestCleanupRequiresTheRunsOwnProcessesConfirmed(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, custodyDouble{"directory", new([]string)})
	h.l.records["shell"] = &recordDouble{settled: true, owner: run.Owner(), process: &ledger.Process{Result: true, Published: true, GroupConfirmed: true}}
	if out, err := h.v.BeginCleanup(context.Background(), BeginCleanupCommand{Run: run, Generation: 1}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("cleanup beside an unconfirmed test-owned process")
	}
	h.l.records["shell"].process.DescendantConfirmed = true
	if _, err := h.v.BeginCleanup(context.Background(), BeginCleanupCommand{Run: run, Generation: 1}); err != nil {
		t.Fatal("cleanup refused beside a confirmed process", err)
	}
}

func TestCleanupRequiresAStartedFileFullyHeld(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, custodyDouble{"directory", new([]string)})
	EditRun(run, func(f *RunFixture) { f.FixtureWriteStarted = true })
	if out, err := h.v.BeginCleanup(context.Background(), BeginCleanupCommand{Run: run, Generation: 1}); out != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("cleanup with a written file not held")
	}
	EditRun(run, func(f *RunFixture) {
		f.FixtureFileIdentity, f.FixtureFileHash, f.FixtureOperation, f.FixtureCustody = identity, "hash", "write", custodyDouble{"file", new([]string)}
	})
	cleanup, err := h.v.BeginCleanup(context.Background(), BeginCleanupCommand{Run: run, Generation: 1})
	if err != nil || !cleanup.HasFile || cleanup.FileOperation != "write" || cleanup.FileHash != "hash" {
		t.Fatal("held file refused", err)
	}
	cleanup.Finish(false)
	if _, err := h.v.DropCustody(context.Background(), DropCustodyCommand{Run: run, File: true}); err != nil {
		t.Fatal(err)
	}
	got := RunFixtureOf(run)
	if got.ScratchCustody != nil || got.FixtureCustody != nil {
		t.Fatal("custody kept after its close was attempted")
	}
	h.l.With(func(held repo.LedgerHeld[*Attempt]) {
		if held.Entry(original).Phase != ledger.Settled {
			t.Fatal("cleanup changed the creation record")
		}
	})
}

func TestCleanupCopiesShareOneCompletion(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, custodyDouble{"directory", new([]string)})
	cleanup, err := h.v.BeginCleanup(context.Background(), BeginCleanupCommand{Run: run, Generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	copied := *cleanup
	copied.Finish(true)
	select {
	case <-run.Released():
	default:
		t.Fatal("a completed cleanup finished through a copy kept the run fenced")
	}
	cleanup.Finish(false)
	cleanup.End()
	if next, err := h.v.BeginRun(context.Background(), BeginRunCommand{OperationID: other, Workspace: "work"}); err != nil || next.Run == nil {
		t.Fatal("no new run after the released cleanup", err)
	}
}

func TestCustodyOperationsRefuseAnyRunButTheCurrentOne(t *testing.T) {
	h := newHarness(t, context.Background())
	directory, file := custodyDouble{"directory", new([]string)}, custodyDouble{"file", new([]string)}
	run := h.created(t, directory)
	if _, err := h.v.KeepFile(context.Background(), KeepFileCommand{Run: run, Custody: file, File: identity, Hash: "hash", Operation: other, Write: true}); err != nil {
		t.Fatal(err)
	}
	foreign := newHarness(t, context.Background()).begin(t)
	stale := RunFixtureFor(context.Background(), h.v, original, "work", nil)
	copied := *run
	for name, handle := range map[string]*Run{"nil": nil, "copied": &copied, "foreign": foreign, "stale": stale} {
		before := RunFixture{}
		if handle != nil {
			before = RunFixtureOf(handle)
		}
		for op, call := range map[string]func() error{
			"KeepScratchCustody": func() error {
				_, err := h.v.KeepScratchCustody(context.Background(), KeepScratchCustodyCommand{Run: handle, Custody: custodyDouble{"other", new([]string)}, Identity: mutation.DirectoryIdentity{Device: "3", Inode: "4"}})
				return err
			},
			"KeepFile": func() error {
				_, err := h.v.KeepFile(context.Background(), KeepFileCommand{Run: handle, Custody: custodyDouble{"other", new([]string)}, Hash: "other", Operation: original, Write: true})
				return err
			},
			"DropFileCustody": func() error {
				_, err := h.v.DropFileCustody(context.Background(), DropFileCustodyCommand{Run: handle})
				return err
			},
			"DropCustody": func() error {
				_, err := h.v.DropCustody(context.Background(), DropCustodyCommand{Run: handle, File: true})
				return err
			},
		} {
			if err := call(); !errors.Is(err, ErrUnavailable) {
				t.Fatal(name, op, "accepted", err)
			}
			if handle != nil && RunFixtureOf(handle) != before {
				t.Fatal(name, op, "changed the handle's custody")
			}
			if f := RunFixtureOf(run); f.ScratchCustody != directory || f.ScratchIdentity != identity || f.FixtureCustody != file || f.FixtureFileHash != "hash" || f.FixtureWriteHash != "hash" || f.FixtureOperation != other {
				t.Fatal(name, op, "changed the current run's custody", f)
			}
		}
	}
	if _, err := h.v.DropCustody(context.Background(), DropCustodyCommand{Run: run, File: true}); err != nil {
		t.Fatal(err)
	}
	if f := RunFixtureOf(run); f.ScratchCustody != nil || f.FixtureCustody != nil {
		t.Fatal("the current run kept its custody", f)
	}
}

func TestCleanupNeverBeginsAfterTheRunIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lifetime, cancel := context.WithCancel(context.Background())
		h := newHarness(t, lifetime)
		var log []string
		run := h.created(t, custodyDouble{"directory", &log})
		cancel()
		synctest.Wait()
		if out, err := h.v.BeginCleanup(context.Background(), BeginCleanupCommand{Run: run, Generation: 1}); out != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatal("cleanup began after the run was cancelled")
		}
		select {
		case <-run.Released():
			t.Fatal("a cancelled run that admitted its scratch released its fence")
		default:
		}
		if len(log) != 0 {
			t.Fatal("custody closed without a cleanup", log)
		}
	})
}
