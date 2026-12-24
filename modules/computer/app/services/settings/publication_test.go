package settings

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/journal"
	rules "github.com/legrch/farol/modules/computer/domain/settings"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

func TestAMovedApprovalIsWithdrawnBeforeTheWriteAndPublishedAfterIt(t *testing.T) {
	s, w := open(t, verified(t))
	got := change(t, s, ChangeCommand{Edit: narrow})
	outcome(t, got, Done, "")
	if order := w.order(); order != "withdraw save publish" || got.Document.Count("revision") != 2 {
		t.Fatal(order)
	}
	got = change(t, s, ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) {
		return d.With("general.openAtLaunch", "computer"), nil
	}})
	outcome(t, got, Done, "")
	if order := w.order(); order != "save" {
		t.Fatal(order)
	}
	w.moved = true
	outcome(t, change(t, s, ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) { return d, nil }}), Done, "")
	if order := w.order(); order != "withdraw save publish" {
		t.Fatal("running Tasks were not asked", order)
	}
}

// Only a write that provably did not happen is refused. Anything after the
// replacement was submitted, or after a serving call may have taken effect, is
// unknown.
func TestWhatIsRefusedAndWhatIsUnknown(t *testing.T) {
	for name, row := range map[string]struct {
		fail   func(*world)
		status Status
		order  string
	}{
		"before the replacement": {func(w *world) { w.save = errPort }, Refused, "withdraw"},
		"tasks unreadable":       {func(w *world) { w.tasks, w.moved = errPort, false }, Done, "withdraw save publish"},
		"after the replacement":  {func(w *world) { w.submit = errPort }, Unknown, "withdraw save"},
		"readback":               {func(w *world) { w.loads = 1 }, Unknown, "withdraw save"},
		"withdrawal":             {func(w *world) { w.withdraw = errPort }, Unknown, "withdraw"},
		"publication":            {func(w *world) { w.publish = errPort }, Unknown, "withdraw save publish"},
	} {
		s, w := open(t, verified(t))
		row.fail(w)
		got := change(t, s, ChangeCommand{Edit: narrow})
		if got.Status != row.status || row.status != Done && got.Code != "SETTINGS_WRITE_FAILED" {
			t.Error(name, got.Status, got.Code)
		}
		if order := w.order(); order != row.order {
			t.Error(name, order)
		}
	}
}

// A Stop begun between the withdrawal and the publication has the store refuse
// the publication before writing: the approval stays withdrawn and nothing is in
// doubt.
func TestAPublicationThatAStopRefusedLeavesNothingInDoubt(t *testing.T) {
	s, w := open(t, verified(t))
	w.publish, w.restricted = failure.New(failure.Refused, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"), true
	got, err := s.Publish(t.Context(), PublishCommand{})
	if err != nil || got.Status != Refused || got.Code != codeAuthority || got.Served.Kind != peer.ServedNone {
		t.Fatalf("%+v %v", got, err)
	}
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Unknown, "SETTINGS_WRITE_FAILED")
	if replaced := replace(t, s, ReplaceCommand{Expected: slot(t, s), Next: pending(), Invalidate: true}); replaced.Publication != repo.DocumentUnknown {
		t.Fatal(replaced.Publication)
	}
	slot(t, s)
	if w.fenced.Load() {
		t.Fatal("a refused publication fenced the writer")
	}
	w.publish, w.restricted = nil, false
	if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Done || got.Served.Kind == peer.ServedNone {
		t.Fatalf("%+v %v", got, err)
	}
	// An end nobody knows is still in doubt, whatever restricts.
	w.publish, w.restricted = errPort, true
	if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Unknown {
		t.Fatalf("%+v %v", got, err)
	}
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Refused, "SETTINGS_UNAVAILABLE")
}

func TestALostServingAnswerFencesEveryLaterWrite(t *testing.T) {
	s, w := open(t, verified(t))
	w.publish = errPort
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Unknown, "SETTINGS_WRITE_FAILED")
	if !w.fenced.Load() {
		t.Fatal("the file is not fenced")
	}
	w.publish = nil
	got := change(t, s, ChangeCommand{Edit: narrow})
	outcome(t, got, Refused, "SETTINGS_UNAVAILABLE")
	if got.Document != nil {
		t.Fatal("a fenced writer shows no document")
	}
}

func TestAWriteWhoseReadbackFailedShowsTheFile(t *testing.T) {
	s, w := open(t, verified(t))
	w.loads = 1
	got := change(t, s, ChangeCommand{Edit: narrow})
	outcome(t, got, Unknown, "SETTINGS_WRITE_FAILED")
	if got.Document.Count("revision") != 2 {
		t.Fatal("the reload was not adopted")
	}
}

// A settlement alone takes the second reading as the proof of the first, when
// nothing was withdrawn: one change, one write, no retry.
func TestASettlementAcceptsItsOwnSecondReading(t *testing.T) {
	calls := 0
	bump := func(d *document.Object) (*document.Object, error) {
		calls++
		return d.With("revision", d.Count("revision")+1), nil
	}
	for name, settle := range map[string]bool{"a settlement": true, "any other change": false} {
		s, w := open(t, verified(t))
		calls = 0
		// The first reading is the settlement's durable check.
		skip := 0
		if settle {
			skip = 1
		}
		got := change(t, s, ChangeCommand{Edit: bump, Settle: settle})
		outcome(t, got, Done, "")
		w.order()
		s.deps.Documents = &late{world: w, after: skip}
		got = change(t, s, ChangeCommand{Edit: bump, Settle: settle})
		if settle && got.Status != Done || !settle && got.Status != Unknown || calls != 2 || w.order() != "save" {
			t.Error(name, got.Status, got.Code, calls)
		}
	}
}

// late fails one reading after letting some through.
type late struct {
	*world
	after int
	done  bool
}

func (l *late) Load() (*document.Object, error) {
	if l.after > 0 {
		l.after--
	} else if !l.done {
		l.done = true
		return nil, errPort
	}
	return l.world.Load()
}

func TestASettlementOverAMovedFileWritesNothing(t *testing.T) {
	s, w := open(t, verified(t))
	w.file = w.file.With("revision", uint64(7))
	got := change(t, s, ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) { return d, nil }, Settle: true})
	outcome(t, got, Refused, "SETTINGS_WRITE_FAILED")
	if !got.SourceChanged || got.Document.Count("revision") != 7 || w.order() != "" {
		t.Fatal(got.SourceChanged)
	}
}

func TestPublishServesTheCurrentDocument(t *testing.T) {
	s, w := open(t, verified(t))
	before, _ := s.Snapshot(t.Context(), SnapshotQuery{})
	w.asked = nil
	got, err := s.Publish(t.Context(), PublishCommand{})
	if err != nil || got.Status != Done || w.order() != "withdraw publish" || got.Sequence <= before.Sequence {
		t.Fatalf("%+v %v %q", got, err, w.order())
	}

	w.publish, w.asked = errPort, nil
	got, _ = s.Publish(t.Context(), PublishCommand{})
	if got.Status != Unknown || got.Code != codeUnavailable {
		t.Fatalf("a failed publication: %+v", got)
	}
}

// Every withdrawal is a new state to show, whatever became of what it was made
// for: a reader must not keep offering an approval that is no longer served.
func TestAWithdrawnApprovalIsAlwaysShown(t *testing.T) {
	for name, row := range map[string]struct {
		direct bool
		run    func(*testing.T, *Service, *world)
	}{
		"a replacement the file refused": {false, func(t *testing.T, s *Service, w *world) {
			expected := slot(t, s)
			w.save = errPort
			if got := replace(t, s, ReplaceCommand{Expected: expected, Next: pending(), Invalidate: true}); got.Publication != repo.DocumentNotWritten {
				t.Error(got.Publication)
			}
		}},
		"a replacement whose caller left": {false, func(t *testing.T, s *Service, w *world) {
			expected := slot(t, s)
			ctx, leave := context.WithCancel(context.Background())
			shown := w.on["withdraw"]
			w.on["withdraw"] = func() { shown(); leave() }
			got, err := s.Replace(ctx, ReplaceCommand{Scope: scope, Expected: expected, Next: pending(), Invalidate: true})
			if err != nil || got.Publication != repo.DocumentNotWritten {
				t.Error(got, err)
			}
		}},
		"a change whose withdrawal failed": {true, func(t *testing.T, s *Service, w *world) {
			w.withdraw = errPort
			outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Unknown, "SETTINGS_WRITE_FAILED")
		}},
		"a publication whose withdrawal failed": {true, func(t *testing.T, s *Service, w *world) {
			w.withdraw = errPort
			if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Unknown {
				t.Error(got, err)
			}
		}},
		"a publication that failed": {true, func(t *testing.T, s *Service, w *world) {
			w.publish = errPort
			if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Unknown {
				t.Error(got, err)
			}
		}},
		"a cut whose withdrawal failed": {false, func(t *testing.T, s *Service, w *world) {
			w.withdraw = errPort
			if got, err := s.Cut(t.Context(), CutCommand{}); err != nil || got.Status != Unknown {
				t.Error(got, err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			s.deps.Delivery = !row.direct
			w.served = true
			sequence := func() uint64 {
				shown, err := s.Snapshot(t.Context(), SnapshotQuery{})
				if err != nil {
					t.Fatal(err)
				}
				return shown.Sequence
			}
			var withdrawn uint64
			w.on = map[string]func(){"withdraw": func() { withdrawn = sequence() }}
			row.run(t, s, w)
			if after := sequence(); withdrawn == 0 || w.served || after <= withdrawn {
				t.Error("not shown", withdrawn, after, w.served)
			}
		})
	}
}

// excludes says a document holds the narrowing of narrow.
func excludes(d *document.Object) bool {
	folders := d.List("computer.workspaces")
	if len(folders) != 1 {
		return false
	}
	folder, _ := folders[0].(*document.Object)
	return len(folder.List("excludedPaths")) == 1
}

// A write that was submitted and never read back leaves the old document shown
// and nothing more: nothing is judged, served or saved over it until the file
// was read. Every turn that wants to reads it once, and the change is not sent
// again.
func TestAWriteNeverReadBackIsNotWrittenOver(t *testing.T) {
	unrelated := ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) {
		return d.With("revision", d.Count("revision")+1).With("general.openAtLaunch", "computer"), nil
	}}
	ctx := context.Background()
	stop := func(s *Service, d *document.Object) StopResult {
		result, err := s.Stop(ctx, StopCommand{
			Selection: rules.Selection{EffectID: "e", ExpectedRevision: d.Count("revision"), ExpectedDigest: rules.DocumentDigest(d),
				ComputerGeneration: d.Count("computer.generation"), ConnectorGeneration: 1, ConsentDigest: rules.ConsentDigest(d)},
			Rule: func(d *document.Object) (*document.Object, error) {
				return d.With("revision", d.Count("revision")+1).With("setup.connect.configured", false), nil
			},
			Current: func() bool { return true },
			Admit:   func(context.Context, journal.StopSettingsPlan) error { return nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		return *result
	}
	for name, row := range map[string]struct {
		// act is one turn; done says it was admitted.
		act func(*testing.T, *Service, *world) (done bool)
		// writes says it saves a document of its own.
		writes bool
	}{
		"publish": {func(t *testing.T, s *Service, w *world) bool {
			result, err := s.Publish(ctx, PublishCommand{})
			if err != nil || result.Status == Done && !excludes(w.published) {
				t.Fatal("served another document", err)
			}
			return result.Status == Done
		}, false},
		"change": {func(t *testing.T, s *Service, _ *world) bool {
			return change(t, s, unrelated).Status == Done
		}, true},
		// The revision the owner approved over is the one of the document read.
		"route": {func(t *testing.T, s *Service, w *world) bool {
			if _, err := s.Route(ctx, RouteCommand{Route: document.New(), Now: "2026-10-04T09:00:00.000Z"}); err != nil {
				t.Fatal(err)
			}
			return w.judged == w.file.Count("revision")
		}, false},
		"clear": {func(t *testing.T, s *Service, _ *world) bool {
			result, err := s.Clear(ctx, ClearCommand{OperationID: "none"})
			if err != nil {
				t.Fatal(err)
			}
			// There is nothing to clear: the answer of a read document.
			return result.Code == "WORKSPACE_MUTATION_NOT_PENDING"
		}, false},
		"stop": {func(t *testing.T, s *Service, w *world) bool {
			return stop(s, w.file).Status == Done
		}, true},
		"delivery read": {func(t *testing.T, s *Service, _ *world) bool {
			result, err := s.Read(ctx, ReadQuery{Scope: scope})
			if err != nil {
				t.Fatal(err)
			}
			return result.Status == "ok"
		}, false},
		"delivery write": {func(t *testing.T, s *Service, w *world) bool {
			expected, err := rules.Project(w.file, scope)
			if err != nil {
				t.Fatal(err)
			}
			return replace(t, s, ReplaceCommand{Expected: expected, Next: pending(), Invalidate: true}).Publication == repo.DocumentCommitted
		}, true},
	} {
		for _, readable := range []bool{true, false} {
			t.Run(fmt.Sprint(name, " readable ", readable), func(t *testing.T) {
				s, w := open(t, verified(t))
				w.ready, w.loads = true, 2
				got := change(t, s, ChangeCommand{Edit: narrow})
				outcome(t, got, Unknown, "SETTINGS_WRITE_FAILED")
				if excludes(got.Document) || !excludes(w.file) || w.order() != "withdraw save" {
					t.Fatal("the old document is not shown over the saved one")
				}
				saved := w.file
				if !readable {
					w.loads = 1
					if row.act(t, s, w) || w.file != saved || w.served || w.order() != "" {
						t.Fatal("admitted over a document never read back")
					}
					return
				}
				if !row.act(t, s, w) || !excludes(w.file) || !row.writes && w.file != saved {
					t.Fatal("not admitted over the document read", w.order())
				}
				shown, err := s.Snapshot(ctx, SnapshotQuery{})
				if err != nil || !excludes(shown.Document) || strings.Count(w.order(), "save") > 1 {
					t.Fatal("the file is not what is shown", err)
				}
			})
		}
	}
}

// The reproduction: a publication and then an unrelated change after the write
// that was never read back serve nothing old and keep the narrowing.
func TestTheNarrowingSurvivesAPublicationAndAnotherChange(t *testing.T) {
	s, w := open(t, verified(t))
	w.loads = 2
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Unknown, "SETTINGS_WRITE_FAILED")
	published, err := s.Publish(context.Background(), PublishCommand{})
	if err != nil || published.Status != Done || !excludes(w.published) {
		t.Fatal("served the approval from before the narrowing", published.Status, err)
	}
	got := change(t, s, ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) {
		return d.With("revision", d.Count("revision")+1).With("general.openAtLaunch", "computer"), nil
	}})
	outcome(t, got, Done, "")
	if !excludes(w.file) || w.file.Text("general.openAtLaunch") != "computer" {
		t.Fatal("the narrowing was written over")
	}
}

// A Stop left unfinished refuses every withdrawal. That is no doubt about the
// document: a delivering writer keeps it, serves nothing, writes nothing that
// would move the approval, and serves it again once the Stop is released.
func TestAWithdrawalRefusedByAStopLeavesTheSettingsReadable(t *testing.T) {
	saved := verified(t)
	s, w := open(t, saved)
	w.withdraw, w.restricted = errPort, true
	refusedPublication := func() {
		t.Helper()
		got, err := s.Publish(t.Context(), PublishCommand{})
		if err != nil || got.Status != Refused || got.Code != codeAuthority || got.Document == nil || got.Served.Kind != peer.ServedNone {
			t.Fatalf("%+v %v", got, err)
		}
	}
	refusedPublication()
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Refused, "SETTINGS_WRITE_FAILED")
	got := replace(t, s, ReplaceCommand{Expected: slot(t, s), Next: pending(), Invalidate: true})
	if got.Publication != repo.DocumentNotWritten {
		t.Fatal(got.Publication)
	}
	refusedPublication()
	if w.fenced.Load() || !document.Same(w.file, saved) {
		t.Fatal("a refusal fenced the writer or wrote")
	}
	w.withdraw, w.restricted = nil, false
	if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Done || got.Served.Kind != peer.ServedGranted {
		t.Fatalf("%+v %v", got, err)
	}
}
