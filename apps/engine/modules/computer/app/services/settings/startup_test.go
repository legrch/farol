package settings

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func initialize(t *testing.T, w *world) (*Service, Outcome) {
	t.Helper()
	s := New(Dependencies{Documents: w, History: w, NewID: func() string { return computerID }})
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

// A file read again is read as at a load: what a load withdraws does not come
// back with the file, whether the withdrawal was never read back or a later
// write was not.
func TestAFileReadAgainKeepsTheWithdrawal(t *testing.T) {
	ctx := context.Background()
	withdrawn := func(d *document.Object) bool { return d != nil && d.Get("setup.computer.verified") == nil }

	// The migration is submitted, never lands and is not read back.
	old := unbound(t)
	w := &world{t: t, file: old}
	w.on = map[string]func(){"saved": func() { w.file, w.loads = old, 1 }}
	w.submit = errPort
	s, _ := initialize(t, w)
	if result, err := s.Attach(ctx, AttachCommand{Authority: w}); err != nil || result.Status != Done {
		t.Fatal(result, err)
	}
	w.submit = nil
	published, err := s.Publish(ctx, PublishCommand{})
	if err != nil || published.Status != Done || !withdrawn(w.published) || !withdrawn(published.Document) {
		t.Fatal("published over the file read again", published.Status, err)
	}

	// The withdrawal is held in memory, and the fallback reading of a later
	// write finds the old file.
	old = unbound(t)
	w = &world{t: t, file: old, save: errPort}
	s = New(Dependencies{Documents: w, History: w, Tasks: w, Models: w, Leases: w, Delivery: true,
		NewID: func() string { return computerID }, WithTimeout: context.WithTimeout})
	answer(t)(s.Initialize(ctx, InitializeCommand{}))
	if result, err := s.Attach(ctx, AttachCommand{Authority: w}); err != nil || result.Status != Done {
		t.Fatal(result, err)
	}
	w.save, w.submit = nil, errPort
	w.on = map[string]func(){"saved": func() { w.file = old }}
	if got := change(t, s, ChangeCommand{Edit: narrow}); got.Status != Unknown || !withdrawn(got.Document) {
		t.Fatal("shown from the file read again", got.Status, got.Code)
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

// A profile that was ever approved had a document. Where it is missing then, no
// default is written over the loss, at this start or a later one; nor where the
// history cannot be asked.
func TestADocumentLostAfterAnApprovalIsNotReplacedByADefault(t *testing.T) {
	for name, w := range map[string]*world{"approved": {approved: true}, "history unreadable": {history: errPort}} {
		for range 2 {
			s, got := initialize(t, w)
			outcome(t, got, Refused, "SETTINGS_READ_FAILED")
			shown, err := s.Snapshot(context.Background(), SnapshotQuery{})
			if err != nil || shown.Document != nil || shown.Error != "SETTINGS_READ_FAILED" {
				t.Fatal(name, shown, err)
			}
			if w.file != nil || w.order() != "" {
				t.Fatal(name, "something was written or served")
			}
		}
	}
	// A saved document is read whatever the history says.
	w := &world{file: verified(t), history: errPort}
	_, got := initialize(t, w)
	outcome(t, got, Done, "")
}

// Once the first document was submitted, config.json may hold it: a failure
// from then on is unknown, and only a failure before it is refused.
func TestAFirstRunThatMayHaveWrittenIsUnknown(t *testing.T) {
	another, err := document.Default("00000000-0000-4000-8000-0000000000ff")
	if err != nil {
		t.Fatal(err)
	}
	for name, row := range map[string]struct {
		file   repo.Documents
		status Status
	}{
		"not submitted":    {&world{save: errPort}, Refused},
		"after the rename": {&world{submit: errPort}, Unknown},
		"unreadable":       {&second{world: &world{}, err: errPort}, Unknown},
		"missing":          {&second{world: &world{}}, Unknown},
		"different":        {&second{world: &world{}, document: another}, Unknown},
	} {
		s := New(Dependencies{Documents: row.file, History: &world{}, NewID: func() string { return computerID }})
		result, err := s.Initialize(context.Background(), InitializeCommand{})
		if err != nil {
			t.Fatal(err)
		}
		if result.Status != row.status || result.Code != "SETTINGS_READ_FAILED" || result.Document != nil {
			t.Error(name, result.Status, result.Code)
		}
	}
}

// second answers the reading that follows the first save.
type second struct {
	*world
	document *document.Object
	err      error
	read     bool
}

func (s *second) Load() (*document.Object, error) {
	if !s.read {
		s.read = true
		return nil, nil
	}
	return s.document, s.err
}
