package folder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	store "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
)

// disk is the real document file; answers is what its next write says instead.
type disk struct {
	repo.Documents
	answers repo.DocumentPublication
}

func (d *disk) SaveConditional(expected, next *document.Object, fence repo.DocumentFence) repo.DocumentWrite {
	if d.answers != 0 {
		return repo.DocumentWrite{Publication: d.answers}
	}
	return d.Documents.SaveConditional(expected, next, fence)
}

// slots is the delivery store over a real settings owner of one document.
func slots(t *testing.T, name string) (Slots, *disk, *app.Service) {
	t.Helper()
	_, fixture := records(t, name)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "config.json"), document.File(fixture.saved), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	documents := &disk{Documents: file}
	owner := app.New(app.Dependencies{Documents: documents, NewID: func() string { return "00000000-0000-4000-8000-000000000999" }})
	if _, err = owner.Initialize(context.Background(), app.InitializeCommand{}); err != nil {
		t.Fatal(err)
	}
	return Slots{Settings: owner, Scope: settings.Scope{ProfileID: "00000000-0000-4000-8000-0000000000dd", OwnerID: "owner-desktop"}}, documents, owner
}

func begun(before delivery.Snapshot) delivery.Change {
	return delivery.Change{Expected: before, Next: &delivery.Pending{Backend: backend, OperationID: edited,
		ProfileID: before.Current.ProfileID, WorkspaceID: folderA, RelativePath: "notes/a.txt",
		ComputerGeneration: before.Current.Generation, BeforeSHA256: "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
		SubmittedAt: "2026-10-04T08:59:00.000Z"}}
}

func TestThePendingEditIsReplacedOverExactlyWhatWasRead(t *testing.T) {
	ctx := context.Background()
	s, _, _ := slots(t, "ready")
	before, err := s.Load(ctx)
	if err != nil || before.Pending != nil || before.Current.Generation == 0 || before.Current.ComputerID == "" || before.Checked == "" {
		t.Fatal(before, err)
	}
	change := begun(before)
	saved, err := s.CompareAndSet(ctx, change)
	if err != nil || saved.Publication != delivery.Committed || saved.Readback == nil || saved.Readback.Revision != before.Revision+1 ||
		saved.Readback.Pending == nil || *saved.Readback.Pending != *change.Next {
		t.Fatal(saved, err)
	}
	// The expectation is now stale: nothing is written over another's record.
	if again, err := s.CompareAndSet(ctx, change); err != nil || again.Publication != delivery.NotWritten || again.Readback != nil {
		t.Fatal(again, err)
	}
	after, err := s.Load(ctx)
	if err != nil || after.Revision != saved.Readback.Revision || *after.Pending != *change.Next {
		t.Fatal(after, err)
	}
	cleared, err := s.CompareAndSet(ctx, delivery.Change{Expected: after, InvalidateVerification: true})
	if err != nil || cleared.Publication != delivery.Committed || cleared.Readback.Pending != nil || !cleared.Readback.VerificationInvalidated || cleared.Readback.Checked != "" {
		t.Fatal(cleared, err)
	}
}

func TestOnlyTheOwnersWordIsNothingWritten(t *testing.T) {
	ctx := context.Background()
	for name, one := range map[string]struct {
		answers repo.DocumentPublication
		change  func(*delivery.Change)
		want    delivery.Publication
	}{
		"refused by the file": {repo.DocumentNotWritten, func(*delivery.Change) {}, delivery.NotWritten},
		"unknown to the file": {repo.DocumentUnknown, func(*delivery.Change) {}, delivery.PublicationUnknown},
		"another journal":     {repo.DocumentUnknown, func(c *delivery.Change) { c.Next.Backend = "" }, delivery.NotWritten},
		"another journal before": {repo.DocumentUnknown, func(c *delivery.Change) {
			held := *c.Next
			held.Backend = ""
			c.Expected.Pending = &held
		}, delivery.NotWritten},
		"another approval": {0, func(c *delivery.Change) { c.Expected.Current.Generation++ }, delivery.NotWritten},
	} {
		s, documents, _ := slots(t, "ready")
		before, err := s.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		change := begun(before)
		one.change(&change)
		documents.answers = one.answers
		saved, err := s.CompareAndSet(ctx, change)
		if err != nil || saved.Publication != one.want || saved.Readback != nil {
			t.Error(name, saved.Publication, err)
		}
	}
}

// failing is a record whose replacement answers with an error.
type failing struct{ Record }

func (failing) Replace(context.Context, app.ReplaceCommand) (*app.ReplaceResult, error) {
	return nil, errors.New("SYNTHETIC_LOST_REPLY")
}

func TestALostReplyIsUnknown(t *testing.T) {
	ctx := context.Background()
	s, _, _ := slots(t, "ready")
	before, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Settings = failing{s.Settings}
	if saved, err := s.CompareAndSet(ctx, begun(before)); err == nil || saved.Publication != delivery.PublicationUnknown {
		t.Fatal(saved, err)
	}
}

func TestARecordThatCannotBeReadIsNeverEmpty(t *testing.T) {
	ctx := context.Background()
	ended, cancel := context.WithCancel(ctx)
	cancel()
	current, _, _ := slots(t, "ready")
	if _, err := current.Load(ended); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	historical, _, _ := slots(t, "legacy")
	lost, _, owner := slots(t, "ready")
	if _, err := owner.Cut(ctx, app.CutCommand{}); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]Slots{"the historical journal": historical, "a lost writer": lost, "no owner": {}} {
		if found, err := s.Load(ctx); !errors.Is(err, absent) {
			t.Error(name, found, err)
		}
	}
}

// composing is a mutation owner that records what its delivery stores to.
type composing struct {
	given delivery.Store
	err   error
}

func (c *composing) Delivery(s delivery.Store) (*delivery.Delivery, error) {
	c.given = s
	return &delivery.Delivery{}, c.err
}

func TestEditsAreComposedOnlyOfEveryPart(t *testing.T) {
	s, _, _ := slots(t, "ready")
	published := Published{Root: &publicationsvc.Service{}}
	owner := &composing{}
	composed, err := NewEdits(owner, s, published)
	if err != nil || composed.Ready(context.Background()) != nil || owner.given != delivery.Store(s) {
		t.Fatal(composed, err)
	}
	refused := errors.New("SYNTHETIC_OWNER")
	for name, compose := range map[string]func() (Edits, error){
		"no mutation owner": func() (Edits, error) { return NewEdits(nil, s, published) },
		"no record":         func() (Edits, error) { return NewEdits(owner, Slots{}, published) },
		"no publication":    func() (Edits, error) { return NewEdits(owner, s, Published{}) },
		"owner refuses":     func() (Edits, error) { return NewEdits(&composing{err: refused}, s, published) },
	} {
		if edits, err := compose(); err == nil || edits.Ready(context.Background()) == nil {
			t.Error(name, edits, err)
		}
	}
	// A launch without a mutation owner serves the commands with no edit.
	var none *composing
	if edits, err := EditsOf(none, s, published); err != nil || edits.Delivery != nil || edits.Ready(context.Background()) == nil {
		t.Error("no mutation owner", edits, err)
	}
	if edits, err := EditsOf(owner, s, published); err != nil || edits.Delivery == nil {
		t.Error("a mutation owner", edits, err)
	}
}
