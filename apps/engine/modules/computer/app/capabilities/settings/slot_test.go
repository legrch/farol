package settings

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
)

// disk is the real document file; answers is what its next write says instead.
type disk struct {
	repo.Documents
	answers settings.DocumentPublication
}

func (d *disk) SaveConditional(expected, next *document.Object, fence repo.DocumentFence) repo.DocumentWrite {
	if d.answers != 0 {
		return repo.DocumentWrite{Publication: d.answers}
	}
	return d.Documents.SaveConditional(expected, next, fence)
}

const (
	folderA = "00000000-0000-4000-8000-000000000001"
	edited  = "00000000-0000-4000-8000-0000000000ee"
)

// recordedDocument is one document of the recorded rows.
func recordedDocument(t *testing.T, name string) *document.Object {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/folder-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct{ Name, Document string }
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	for _, one := range table.Cases {
		if one.Name == "document:"+name {
			value, err := document.Decode([]byte(one.Document))
			if err != nil {
				t.Fatal(err)
			}
			object, _ := value.(*document.Object)
			return object
		}
	}
	t.Fatal("no document", name)
	return nil
}

// slots is the delivery store over a real settings owner of one document.
func slots(t *testing.T, name string) (deliveries, *disk, *Capability) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "config.json"), document.File(recordedDocument(t, name)), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := settingsrepo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	documents := &disk{Documents: file}
	owner := New(Dependencies{Documents: documents, NewID: func() string { return "00000000-0000-4000-8000-000000000999" }})
	owner.Initialize(context.Background(), false)
	return deliveries{Settings: owner, Scope: settings.Scope{ProfileID: "00000000-0000-4000-8000-0000000000dd", OwnerID: "owner-desktop"}}, documents, owner
}

func begun(before delivery.Snapshot) delivery.Change {
	return delivery.Change{Expected: before, Next: &delivery.Pending{Backend: "go-owner-v2", OperationID: edited,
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
		answers settings.DocumentPublication
		change  func(*delivery.Change)
		want    delivery.Publication
	}{
		"refused by the file": {settings.DocumentNotWritten, func(*delivery.Change) {}, delivery.NotWritten},
		"unknown to the file": {settings.DocumentUnknown, func(*delivery.Change) {}, delivery.Unknown},
		"another journal":     {settings.DocumentUnknown, func(c *delivery.Change) { c.Next.Backend = "" }, delivery.NotWritten},
		"another journal before": {settings.DocumentUnknown, func(c *delivery.Change) {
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

// lostReply is a record whose replacement answers with an error.
type lostReply struct{ slotRecord }

func (lostReply) Replace(context.Context, Replacing) *Replaced { return nil }

func TestALostReplyIsUnknown(t *testing.T) {
	ctx := context.Background()
	s, _, _ := slots(t, "ready")
	before, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Settings = lostReply{s.Settings}
	if saved, err := s.CompareAndSet(ctx, begun(before)); err == nil || saved.Publication != delivery.Unknown {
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
	owner.Cut(ctx)
	for name, s := range map[string]deliveries{"the historical journal": historical, "a lost writer": lost, "no owner": {}} {
		if found, err := s.Load(ctx); !errors.Is(err, errRecord) {
			t.Error(name, found, err)
		}
	}
}

// The store of an absent owner holds nothing that could be read or written.
func TestTheStoreOfAnAbsentOwnerDoesNothing(t *testing.T) {
	slotView := (*Capability)(nil).Slot(settings.Scope{})
	if _, err := slotView.Load(t.Context()); !errors.Is(err, errRecord) {
		t.Fatal(err)
	}
	if saved, err := slotView.CompareAndSet(t.Context(), delivery.Change{}); err != nil || saved.Publication != delivery.NotWritten {
		t.Fatal(saved, err)
	}
}
