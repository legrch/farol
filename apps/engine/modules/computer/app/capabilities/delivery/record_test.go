package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

// disk is the real document file; answers is what its next write says instead.
type disk struct {
	repoport.Documents
	answers document.Written
}

func (d *disk) ReplaceDocument(p repoport.ReplaceDocumentParams) repoport.DocumentWrite {
	if d.answers != 0 {
		return repoport.DocumentWrite{Written: d.answers}
	}
	return d.Documents.ReplaceDocument(p)
}

// recordedDocument is one document of the recorded rows.
func recordedDocument(t *testing.T, name string) *document.Object {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/folder-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct {
			Name     string
			Document string
		}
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
func slots(t *testing.T, name string) (deliveries, *disk, *settingscap.Capability) {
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
	owner := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		Documents: documents,
		IDs:       folderIDs(func() string { return "00000000-0000-4000-8000-000000000999" }),
	}))
	owner.Initialize(context.Background(), false)
	store := Record(owner, settings.Scope{
		ProfileID: "00000000-0000-4000-8000-0000000000dd",
		OwnerID:   "owner-desktop",
	})
	return store.(deliveries), documents, owner
}

func begun(before delivery.Snapshot) delivery.Change {
	return delivery.Change{
		Expected: before,
		Next: &delivery.Pending{
			Backend:            "go-owner-v2",
			OperationID:        edited,
			ProfileID:          before.Current.ProfileID,
			WorkspaceID:        folderA,
			RelativePath:       "notes/a.txt",
			ComputerGeneration: before.Current.Generation,
			BeforeSHA256:       "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
			SubmittedAt:        "2026-10-04T08:59:00.000Z",
		},
	}
}

func TestThePendingEditIsReplacedOverExactlyWhatWasRead(t *testing.T) {
	ctx := context.Background()
	s, _, _ := slots(t, "ready")
	before, err := s.LoadDelivery(ctx)
	if err != nil || before.Pending != nil || before.Current.Generation == 0 || before.Current.ComputerID == "" || before.Checked == "" {
		t.Fatal(before, err)
	}
	change := begun(before)
	saved, err := s.SaveDelivery(ctx, change)
	if err != nil || saved.Written != document.Committed || saved.Readback == nil || saved.Readback.Revision != before.Revision+1 ||
		saved.Readback.Pending == nil || *saved.Readback.Pending != *change.Next {
		t.Fatal(saved, err)
	}
	// The expectation is now stale: nothing is written over another's record.
	if again, err := s.SaveDelivery(ctx, change); err != nil || again.Written != document.NotWritten || again.Readback != nil {
		t.Fatal(again, err)
	}
	after, err := s.LoadDelivery(ctx)
	if err != nil || after.Revision != saved.Readback.Revision || *after.Pending != *change.Next {
		t.Fatal(after, err)
	}
	cleared, err := s.SaveDelivery(ctx, delivery.Change{
		Expected:               after,
		InvalidateVerification: true,
	})
	if err != nil || cleared.Written != document.Committed || cleared.Readback.Pending != nil || !cleared.Readback.VerificationInvalidated || cleared.Readback.Checked != "" {
		t.Fatal(cleared, err)
	}
}

func TestOnlyTheOwnersWordIsNothingWritten(t *testing.T) {
	ctx := context.Background()
	for name, one := range map[string]struct {
		answers document.Written
		change  func(*delivery.Change)
		want    document.Written
	}{
		"refused by the file": {document.NotWritten, func(*delivery.Change) {}, document.NotWritten},
		"unknown to the file": {document.Unknown, func(*delivery.Change) {}, document.Unknown},
		"another journal":     {document.Unknown, func(c *delivery.Change) { c.Next.Backend = "" }, document.NotWritten},
		"another journal before": {document.Unknown, func(c *delivery.Change) {
			held := *c.Next
			held.Backend = ""
			c.Expected.Pending = &held
		}, document.NotWritten},
		"another approval": {0, func(c *delivery.Change) { c.Expected.Current.Generation++ }, document.NotWritten},
	} {
		s, documents, _ := slots(t, "ready")
		before, err := s.LoadDelivery(ctx)
		if err != nil {
			t.Fatal(err)
		}
		change := begun(before)
		one.change(&change)
		documents.answers = one.answers
		saved, err := s.SaveDelivery(ctx, change)
		if err != nil || saved.Written != one.want || saved.Readback != nil {
			t.Error(name, saved.Written, err)
		}
	}
}

// lostReply is a record whose replacement answers with an error.
type lostReply struct {
	deliveryRecord
}

func (lostReply) Replace(context.Context, settingscap.Replacing) *settingscap.Replaced { return nil }

func TestALostReplyIsUnknown(t *testing.T) {
	ctx := context.Background()
	s, _, _ := slots(t, "ready")
	before, err := s.LoadDelivery(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Settings = lostReply{s.Settings}
	if saved, err := s.SaveDelivery(ctx, begun(before)); err == nil || saved.Written != document.Unknown {
		t.Fatal(saved, err)
	}
}

func TestARecordThatCannotBeReadIsNeverEmpty(t *testing.T) {
	ctx := context.Background()
	ended, cancel := context.WithCancel(ctx)
	cancel()
	current, _, _ := slots(t, "ready")
	if _, err := current.LoadDelivery(ended); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	historical, _, _ := slots(t, "legacy")
	lost, _, owner := slots(t, "ready")
	owner.Cut(ctx)
	for name, s := range map[string]deliveries{
		"the historical journal": historical,
		"a lost writer":          lost,
		"no owner":               {},
	} {
		if found, err := s.LoadDelivery(ctx); !errors.Is(err, errRecord) {
			t.Error(name, found, err)
		}
	}
}

// The store of an absent owner holds nothing that could be read or written.
func TestTheStoreOfAnAbsentOwnerDoesNothing(t *testing.T) {
	view := Record(nil, settings.Scope{})
	if _, err := view.LoadDelivery(t.Context()); !errors.Is(err, errRecord) {
		t.Fatal(err)
	}
	if saved, err := view.SaveDelivery(t.Context(), delivery.Change{}); err != nil || saved.Written != document.NotWritten {
		t.Fatal(saved, err)
	}
}
