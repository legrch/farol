package settings

import (
	"context"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

func initialize(t *testing.T, w *world) (*Capability, Outcome) {
	t.Helper()
	s := New(settingsfixture.Complete(Deps{
		Documents: w,
		History:   w,
		IDs:       freshIDs(func() string { return computerID }),
	}))
	result := s.Initialize(context.Background(), false)
	return s, result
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
	w := &world{
		file: unbound(t),
		save: errPort,
	}
	s, got := initialize(t, w)
	outcome(t, got, Done, "")
	shown := s.Snapshot(context.Background())
	if shown.Document.Get("setup.computer.verified") != nil || shown.Document.Count("revision") != 1 ||
		w.file.Get("setup.computer.verified") == nil {
		t.Fatal(shown)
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
	w := &world{
		t:    t,
		file: old,
	}
	w.on = map[string]func(){"saved": func() { w.file, w.loads = old, 1 }}
	w.submit = errPort
	s, _ := initialize(t, w)
	if !s.Attach(w) {
		t.Fatal("not bound")
	}
	w.submit = nil
	published := s.Publish(ctx, Left{})
	if published.Status != Done || !withdrawn(w.published) || !withdrawn(published.Document) {
		t.Fatal("published over the file read again", published.Status)
	}

	// The withdrawal is held in memory, and the fallback reading of a later
	// write finds the old file.
	old = unbound(t)
	w = &world{
		t:    t,
		file: old,
		save: errPort,
	}
	s = New(settingsfixture.Complete(Deps{
		Documents: w,
		History:   w,
		Tasks:     w,
		Leases:    w,
		Delivery:  true,
		IDs:       freshIDs(func() string { return computerID }),
		Deadlines: systemclock.System{},
	}))
	s.Initialize(ctx, false)
	if !s.Attach(w) {
		t.Fatal("not bound")
	}
	w.save, w.submit = nil, errPort
	w.on = map[string]func(){"saved": func() { w.file = old }}
	if got := change(t, s, excluding("/a/b")); got.Status != Unknown || !withdrawn(got.Document) {
		t.Fatal("shown from the file read again", got.Status, got.Code)
	}
}

func TestAnUnusableFileKeepsItsAnswer(t *testing.T) {
	for _, state := range []error{domain.ErrSettingsCorrupt, domain.ErrSettingsUnsafe, domain.ErrSettingsRename, errPort} {
		s := New(settingsfixture.Complete(Deps{Documents: failing{err: state}}))
		result := s.Initialize(context.Background(), false)
		want := state.Error()
		if state == errPort {
			want = "SETTINGS_READ_FAILED"
		}
		outcome(t, result, Refused, want)
		if shown := s.Snapshot(context.Background()); !strings.HasPrefix(want, shown.Error) {
			t.Fatal(shown.Error)
		}
	}
}

// failing is a file that cannot be read.
type failing struct {
	*world
	err error
}

func (f failing) LoadDocument() (*document.Object, error) { return nil, f.err }

// A profile that was ever approved had a document. Where it is missing then, no
// default is written over the loss, at this start or a later one; nor where the
// history cannot be asked.
func TestADocumentLostAfterAnApprovalIsNotReplacedByADefault(t *testing.T) {
	for name, w := range map[string]*world{
		"approved":           {approved: true},
		"history unreadable": {history: errPort},
	} {
		for range 2 {
			s, got := initialize(t, w)
			outcome(t, got, Refused, "SETTINGS_READ_FAILED")
			shown := s.Snapshot(context.Background())
			if shown.Document != nil || shown.Error != "SETTINGS_READ_FAILED" {
				t.Fatal(name, shown)
			}
			if w.file != nil || w.order() != "" {
				t.Fatal(name, "something was written or served")
			}
		}
	}
	// A saved document is read whatever the history says.
	w := &world{
		file:    verified(t),
		history: errPort,
	}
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
		file   repoport.Documents
		status Status
	}{
		"not submitted":    {&world{save: errPort}, Refused},
		"after the rename": {&world{submit: errPort}, Unknown},
		"unreadable": {&second{
			world: &world{},
			err:   errPort,
		}, Unknown},
		"missing": {&second{world: &world{}}, Unknown},
		"different": {&second{
			world:    &world{},
			document: another,
		}, Unknown},
	} {
		s := New(settingsfixture.Complete(Deps{
			Documents: row.file,
			History:   &world{},
			IDs:       freshIDs(func() string { return computerID }),
		}))
		result := s.Initialize(context.Background(), false)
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

func (s *second) LoadDocument() (*document.Object, error) {
	if !s.read {
		s.read = true
		return nil, nil
	}
	return s.document, s.err
}
