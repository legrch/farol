package folder

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/changes"
)

const (
	folderA = "00000000-0000-4000-8000-000000000001"
	pendedA = "00000000-0000-4000-8000-0000000000ee"
)

// world is every port of the service over one document held in memory, which
// the real domain rules change.
type world struct {
	t   *testing.T
	doc *document.Object
	// journal and unreadable are what the historical journal answers.
	journal    *capabilityport.FolderRecorded
	unreadable error
	calls      []string
	// landed are the writes that reach the document though their answer is
	// replaced.
	landed map[string]bool
	// reading runs while the historical journal is read.
	reading func()
	// hides is the write after which the document cannot be shown.
	hides string
	// answers replace what the owners would say.
	recorded  map[string]connector.Recorded
	failed    error
	unsent    bool
	offered   *capabilityport.FolderOffer
	ackFailed error
}

// opened loads a saved document with a pending edit.
func opened(t *testing.T, name string) (*world, *Service) {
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
	w := &world{
		t:        t,
		recorded: map[string]connector.Recorded{},
	}
	for _, one := range table.Cases {
		if one.Name == "document:"+name {
			value, err := document.Decode([]byte(one.Document))
			if err != nil {
				t.Fatal(err)
			}
			w.doc, _ = value.(*document.Object)
		}
	}
	if w.doc == nil {
		t.Fatal("no document", name)
	}
	return w, New(Deps{
		Deadlines: systemclock.System{},
		Records:   w,
		Edits:     w,
		Journal:   w,
	})
}

func (w *world) note(call string) { w.calls = append(w.calls, call) }

// called counts one kind of call.
func (w *world) called(kind string) int {
	count := 0
	for _, call := range w.calls {
		if call == kind {
			count++
		}
	}
	return count
}

func (w *world) Current(context.Context) *document.Object {
	if w.hides != "" && w.called(w.hides) != 0 {
		return nil
	}
	return w.doc
}

func (w *world) write(kind string, change settings.Change) connector.Recorded {
	w.note(kind)
	if answer, scripted := w.recorded[kind]; scripted {
		if w.landed[kind] {
			w.doc, _ = change(w.doc)
		}
		return answer
	}
	next, err := change(w.doc)
	if err != nil {
		return connector.Recorded{
			Status:   connector.RecordRefused,
			Code:     err.Error(),
			Document: w.doc,
		}
	}
	w.doc = next
	return connector.Recorded{
		Status:   connector.RecordDone,
		Document: next,
	}
}

// named is how a change is noted.
func named(change request.Change) string {
	if change.Kind == "drift" {
		return "withdraw"
	}
	return change.Kind
}

// Record notes the change by its kind and applies it. One decided over another
// revision, or while the admission is closed, writes nothing.
func (w *world) Record(_ context.Context, change request.Change) connector.Recorded {
	if change.Closed || change.Revision != nil && *change.Revision != w.doc.Count("revision") {
		w.note(named(change))
		return connector.Recorded{
			Status:   connector.RecordRefused,
			Code:     "AUTHORITY_CHANGE_IN_PROGRESS",
			Document: w.doc,
		}
	}
	return w.write(named(change), func(before *document.Object) (*document.Object, error) { return changes.Over(change, before) })
}

func (w *world) Read(context.Context, delivery.Pending) (*capabilityport.FolderRecorded, error) {
	w.note("journal")
	if w.reading != nil {
		w.reading()
	}
	return w.journal, w.unreadable
}

func (w *world) Clear(context.Context, string) connector.Recorded {
	return w.write("clear", settings.ClearEdit)
}

func (w *world) offer(kind string) (*capabilityport.FolderOffer, error) {
	w.note(kind)
	if w.unsent {
		return nil, capabilityport.EditUnsent
	}
	if w.offered == nil {
		return nil, errors.New("SYNTHETIC_LOST_ANSWER")
	}
	out := *w.offered
	return &out, nil
}

func (w *world) Observe(context.Context, delivery.Pending) (*capabilityport.FolderOffer, error) {
	return w.offer("observe")
}

func (w *world) Acknowledge(context.Context, capabilityport.FolderReceipt) error {
	w.note("ack")
	return w.ackFailed
}

// completed is an edit that wrote.
var completed = &capabilityport.FolderOffer{
	Receipt:     capabilityport.FolderReceipt{ID: "1"},
	OperationID: pendedA,
	WorkspaceID: folderA,
	Phase:       "completed",
	Written:     &mutation.Receipt{RelativePath: "a.txt"},
	Retention:   "durable",
}

func must[T any](t *testing.T) func(T, error) T {
	return func(value T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func expect(t *testing.T, got connector.Outcome, status connector.RecordStatus, code string) {
	t.Helper()
	if got.Status != status || got.Code != code {
		t.Fatalf("answered %d %q, want %d %q", got.Status, got.Code, status, code)
	}
}

// limited fails a record write whose context the caller can end or which has no
// time limit.
type limited struct {
	*world
	writes map[string]bool
}

func (l limited) seen(ctx context.Context, kind string) {
	l.t.Helper()
	l.writes[kind] = true
	if _, bounded := ctx.Deadline(); !bounded || ctx.Err() != nil {
		l.t.Error(kind, "was written under", ctx.Err(), bounded)
	}
}

func (l limited) Record(ctx context.Context, change request.Change) connector.Recorded {
	l.seen(ctx, named(change))
	return l.world.Record(ctx, change)
}

func (l limited) Clear(ctx context.Context, operationID string) connector.Recorded {
	l.seen(ctx, "clear")
	return l.world.Clear(ctx, operationID)
}

func TestEveryRecordWriteIsDetachedAndBounded(t *testing.T) {
	writes := map[string]bool{}
	over := func(documentText string) (*world, *Service) {
		w, s := opened(t, documentText)
		s.deps.Records = limited{w, writes}
		return w, s
	}
	w, s := over("legacy")
	w.journal = &capabilityport.FolderRecorded{Phase: "prepared"}
	_, _ = s.ObserveFolder(context.Background(), ObserveFolderCommand{OperationID: pendedA})
	_, _ = s.AcknowledgeFolder(context.Background(), AcknowledgeFolderCommand{OperationID: pendedA})
	for _, kind := range []string{"uncertain", "clear"} {
		if !writes[kind] {
			t.Error(kind, "was not reached")
		}
	}
}

// Only a record that may have taken effect holds its acknowledgement back.
func TestASettledHistoricalRecordNeedsNoMark(t *testing.T) {
	for name, record := range map[string]*capabilityport.FolderRecorded{
		"never admitted": nil,
		"failed":         {Phase: "failed", Failure: "WORKSPACE_MUTATION_CONFLICT"},
	} {
		w, s := opened(t, "legacy")
		w.journal = record
		got := must[*AcknowledgeFolderResult](t)(s.AcknowledgeFolder(context.Background(), AcknowledgeFolderCommand{OperationID: pendedA})).Outcome
		if got.Status != connector.RecordDone || w.doc.Flag(marked) {
			t.Error(name, got, w.calls)
		}
	}
}
