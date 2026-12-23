package settings

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/document"
	rules "github.com/legrch/farol/modules/computer/domain/settings"
)

func initialize(t *testing.T, w *world) (*Service, Outcome) {
	t.Helper()
	s := New(Dependencies{Documents: w, NewID: func() string { return computerID }})
	result, err := s.Initialize(context.Background(), InitializeCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return s, result.Outcome
}

func TestAFirstRunSavesTheDefault(t *testing.T) {
	w := &world{}
	_, got := initialize(t, w)
	outcome(t, got, Done, "")
	if w.order() != "save" || got.Document.Count("revision") != 1 || got.Document.Text("computer.computerId") != computerID {
		t.Fatal("default")
	}
	// A file that stays absent is not a first run that succeeded.
	_, got = initialize(t, &world{loads: 1})
	outcome(t, got, Refused, "SETTINGS_READ_FAILED")
}

// unbound is a saved verification of a folder without its identity, which a
// load withdraws.
func unbound(t *testing.T) *document.Object {
	d := verified(t)
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	return d.With("computer.workspaces", []any{folder.Without("rootIdentity")})
}

func TestALoadMigratesUnderOneRevision(t *testing.T) {
	w := &world{file: unbound(t)}
	_, got := initialize(t, w)
	outcome(t, got, Done, "")
	if w.order() != "save" || got.Document.Count("revision") != 2 || w.file.Get("setup.computer.verified") != nil {
		t.Fatal(got.Document.Count("revision"))
	}
	// Nothing left to do writes nothing.
	_, got = initialize(t, w)
	if w.order() != "" || got.Document.Count("revision") != 2 {
		t.Fatal("migrated twice")
	}
}

func TestAWithdrawalThatCannotBeSavedIsStillShown(t *testing.T) {
	w := &world{file: unbound(t), save: errPort}
	s, got := initialize(t, w)
	outcome(t, got, Done, "")
	shown, err := s.Snapshot(context.Background(), SnapshotQuery{})
	if err != nil || shown.Document.Get("setup.computer.verified") != nil || shown.Document.Count("revision") != 1 ||
		w.file.Get("setup.computer.verified") == nil {
		t.Fatal(err)
	}
}

func TestAnUnusableFileKeepsItsAnswer(t *testing.T) {
	for _, state := range []error{rules.Corrupt, rules.Unsafe, rules.RenameRequired, errPort} {
		s := New(Dependencies{Documents: failing{err: state}})
		result, err := s.Initialize(context.Background(), InitializeCommand{})
		if err != nil {
			t.Fatal(err)
		}
		want := state.Error()
		if state == errPort {
			want = "SETTINGS_READ_FAILED"
		}
		outcome(t, result.Outcome, Refused, want)
		if shown, err := s.Snapshot(context.Background(), SnapshotQuery{}); err != nil || !strings.HasPrefix(want, shown.Error) {
			t.Fatal(shown.Error, err)
		}
	}
}

// failing is a file that cannot be read.
type failing struct {
	*world
	err error
}

func (f failing) Load() (*document.Object, error) { return nil, f.err }
