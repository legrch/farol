package settings

import (
	"context"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

func (stopRefusal) Error() string { return "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" }

// world is every port: a file in memory and the owners around it, each with the
// failure a test gives it, and the order they were asked in.
type world struct {
	// full is a volume that takes no write as large as a publication.
	full error
	// now is the owner's clock.
	now   time.Time
	t     *testing.T
	file  *document.Object
	asked []string
	// save fails before the replacement, submit after it.
	save, submit, withdraw, publish, tasks error
	// stays has a save that was sent leave the old document.
	stays bool
	// hold is the engine's own stop of serving.
	hold error
	// loads fails that many of the next readings.
	loads   int
	moved   bool
	ready   bool
	held    bool
	invalid bool
	// approved says the access store ever held an approval; history fails that
	// question.
	approved bool
	history  error
	// restricted says a pending original Stop restricts the access store.
	restricted bool
	// fenced is set from whichever call marks a loss.
	fenced atomic.Bool
	// on runs inside the named port call, before it answers.
	on      map[string]func()
	onFence func()
	// served says an approval is served: a withdrawal ends it, also a failed one.
	served       bool
	publications int
	// published is the document of the last publication, judged the revision
	// the model policy was last asked about.
	published *document.Object
	judged    uint64
	// carried is the measurement the last publication or amendment was given. amend
	// fails telling it, and gone says that nobody took what was told.
	carried *settings.Controls
	amend   error
	gone    bool
	// bounded says the last withdrawal had a deadline of its own.
	bounded bool
	mark    mark
}

// mark is the mark of what is withheld, in memory: what it holds, the failures a
// test gives it and what was asked of it.
type mark struct {
	held          settings.HeldAccess
	write, remove error
	asked         []string
	hang          map[string]chan struct{}
}

// verified is a document with one checked folder.
func verified(t *testing.T) *document.Object {
	t.Helper()
	first, err := document.Default(computerID)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := document.Decode([]byte(`{"workspaceId":"` + folderID + `","root":"/a","label":"A","access":"read","excludedPaths":[],"rootIdentity":{"device":"1","inode":"2"},"accessCheck":{"buildId":"` + strings.Repeat("c", 64) +
		`","computerGeneration":1,"verifiedAt":"2026-10-04T09:00:00.000Z","rootIdentity":{"device":"1","inode":"2"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	proof, err := document.Decode([]byte(`{"profile":"readonly-computer/1","configRevision":1,"workspaceId":"` + folderID +
		`","runtimeGeneration":"r","buildId":"` + strings.Repeat("c", 64) + `","protocol":"p","verifiedAt":"2026-10-04T09:00:00.000Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	d, err := document.Parse(first.With("computer.workspaces", []any{folder}).
		With("setup.computer.configured", true).With("setup.computer.reachable", "reachable").
		With("setup.computer.verified", proof).With("computer.commands", "workspace").With("computer.filePolicy", "approved-roots-v1"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// open is an owner over a saved document, loaded and serving.
func open(t *testing.T, saved *document.Object) (*Service, *world) {
	t.Helper()
	return started(t, &world{t: t, file: saved})
}

// started is an owner over what the world holds, as the next start finds it.
func started(t *testing.T, w *world) (*Service, *world) {
	t.Helper()
	s := New(Dependencies{Documents: w, Held: &w.mark, Timers: systemTimers{}, History: w, Stops: w, Tasks: w, Models: w, Leases: w, Delivery: true, NewID: func() string { return computerID },
		WithTimeout: context.WithTimeout, Hold: (&holds{}).Hold, Now: func() time.Time { return w.now }})
	answer(t)(s.Initialize(context.Background(), InitializeCommand{}))
	if !Attach(s, w) {
		t.Fatal("not bound")
	}
	w.asked = nil
	return s, w
}

// answer refuses a method that answers with an error.
func answer(t *testing.T) func(any, error) {
	return func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func change(t *testing.T, s *Service, command request.Change, also ...stated) Outcome {
	t.Helper()
	result, err := s.change(context.Background(), command, beside(also))
	if err != nil {
		t.Fatal(err)
	}
	return result.Outcome
}

func TestAttachOnceAndShowWhyNothingIsShown(t *testing.T) {
	s := New(Dependencies{Documents: &world{}, History: &world{}})
	shown, err := s.Snapshot(context.Background(), SnapshotQuery{})
	if err != nil || shown.Document != nil || shown.Error != "SETTINGS_READ_FAILED" {
		t.Fatal(shown, err)
	}
	s, w := open(t, verified(t))
	if Attach(s, w) || Attach(New(Dependencies{Documents: &world{}, History: &world{}}), nil) {
		t.Fatal("a second authority, or none, was bound")
	}
	if shown, err = s.Snapshot(context.Background(), SnapshotQuery{}); err != nil || shown.Document.Text("computer.computerId") != computerID {
		t.Fatal(err)
	}
}

// What is served is captured with the document and its sequence, at each mark.
// A waiter that was not there for a withdrawal and the publication after it
// therefore reads another publication than the one it held.
func TestAStateCarriesWhatWasServedAtItsMark(t *testing.T) {
	w := &world{t: t, file: verified(t)}
	s, _ := initialize(t, w)
	ctx := t.Context()
	if held, _ := s.Snapshot(ctx, SnapshotQuery{}); held.Served.Kind != settings.ServedNone {
		t.Fatalf("served before an authority: %+v", held.Served)
	}
	if !Attach(s, w) {
		t.Fatal("not bound")
	}
	s.deps.BuildID = strings.Repeat("c", 64)
	first, err := s.Publish(ctx, PublishCommand{})
	if err != nil || !first.Steps.Folders || first.Served.Publication == nil || first.Served.Publication.Fence != "1" {
		t.Fatal("the first publication", first, err)
	}

	// The authority's own change shows only with the next mark.
	w.served = false
	if held, _ := s.Snapshot(ctx, SnapshotQuery{}); held.Sequence != first.Sequence || held.Served != first.Served {
		t.Fatalf("read past the mark: %+v", held.Served)
	}

	if _, err := s.Publish(ctx, PublishCommand{}); err != nil {
		t.Fatal(err)
	}
	late, err := s.Watch(ctx, WatchQuery{After: first.Sequence})
	if err != nil || late.Steps != first.Steps || first.Folders.Identified != 1 || !reflect.DeepEqual(late.Folders, first.Folders) || late.Served.Kind != settings.ServedGranted || late.Served.Publication.Fence != "2" || late.Sequence <= first.Sequence {
		t.Fatalf("after the withdrawal and the publication: %+v %v", late, err)
	}
}

func TestOnlyAnEnabledWithheldShellIsExplained(t *testing.T) {
	on := verified(t)
	off := on.With("computer.commands", "none")
	full := on.With("computer.commands", "full")
	for _, first := range []*document.Object{on, off} {
		s, _ := open(t, first)
		BindShell(s, "executable_integrity")
		for _, doc := range []*document.Object{first, on, off, full, on} {
			s.adopt(doc)
			snapshot, err := s.Snapshot(t.Context(), SnapshotQuery{})
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if doc == on {
				want = "executable_integrity"
			}
			if snapshot.Folders.ShellRefusal != want || snapshot.Folders.CommandsReady != access.Describe(doc).CommandsReady {
				t.Fatal(snapshot.Folders)
			}
		}
	}
	s, _ := open(t, on)
	BindShell(s, "")
	if got := s.shown().Folders.ShellRefusal; got != "" {
		t.Fatal("available shell reported", got)
	}
	BindShell(s, "/private/path")
	if got := s.shown().Folders.ShellRefusal; got != "unclassified" {
		t.Fatal("native text escaped", got)
	}
}

func TestUnknownOutcomeShowsTheLastSnapshot(t *testing.T) {
	s, _ := open(t, verified(t))
	before, err := s.Snapshot(t.Context(), SnapshotQuery{})
	if err != nil {
		t.Fatal(err)
	}
	got := s.unknown(codeUncertain)
	if got.Status != Unknown || got.Code != codeUncertain || got.Sequence != before.Sequence || got.Document.Text("computer.computerId") != computerID {
		t.Fatal(got)
	}
}
