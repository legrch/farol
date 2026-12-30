package settings

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	guide "github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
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

// behind holds a measurement that no publication has carried.
func behind(s *Service, digest string) {
	s.measured.enabled, s.measured.held = true, &rules.Controls{ExecutableSHA256: digest}
}

// A measurement the served publication lacks travels with the change that states
// it, also where that moves no approval.
func TestAWritePublishesWhatTheAuthorityHasMeasuredSince(t *testing.T) {
	s, w := open(t, verified(t))
	stated := func() func() { return func() {} }
	behind(s, "a")
	outcome(t, change(t, s, ChangeCommand{Beside: stated, Edit: func(d *document.Object) (*document.Object, error) {
		return d.With("general.openAtLaunch", "computer"), nil
	}}), Done, "")
	if order := w.order(); order != "withdraw save publish" {
		t.Fatal(order)
	}
	// While a Stop refuses every serving call the measurement waits: the write
	// that moves nothing else is still saved.
	behind(s, "b")
	w.withdraw, w.restricted = errStop, true
	outcome(t, change(t, s, ChangeCommand{Beside: stated, Edit: func(d *document.Object) (*document.Object, error) {
		return d.With("general.openAtLaunch", "home"), nil
	}}), Done, "")
	if order := w.order(); order != "save" {
		t.Fatal("a measurement alone asked for a withdrawal under a Stop", order)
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
		"withdrawal":             {func(w *world) { w.withdraw = errPort }, Done, "withdraw hold save"},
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
	w.publish, w.restricted = errStop, true
	got, err := s.Publish(t.Context(), PublishCommand{})
	if err != nil || got.Status != Refused || got.Code != codeAuthority || got.Served.Kind != rules.ServedNone {
		t.Fatalf("%+v %v", got, err)
	}
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Unknown, "SETTINGS_WRITE_FAILED")
	if replaced := replace(t, s, ReplaceCommand{Expected: slot(t, s), Next: pending(), Invalidate: true}); replaced.Publication != rules.DocumentUnknown {
		t.Fatal(replaced.Publication)
	}
	slot(t, s)
	if w.fenced.Load() {
		t.Fatal("a refused publication fenced the writer")
	}
	w.publish, w.restricted = nil, false
	if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Done || got.Served.Kind == rules.ServedNone {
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
			if got := replace(t, s, ReplaceCommand{Expected: expected, Next: pending(), Invalidate: true}); got.Publication != rules.DocumentNotWritten {
				t.Error(got.Publication)
			}
		}},
		"a replacement whose caller left": {false, func(t *testing.T, s *Service, w *world) {
			expected := slot(t, s)
			ctx, leave := context.WithCancel(context.Background())
			shown := w.on["withdraw"]
			w.on["withdraw"] = func() { shown(); leave() }
			got, err := s.Replace(ctx, ReplaceCommand{Scope: scope, Expected: expected, Next: pending(), Invalidate: true})
			if err != nil || got.Publication != rules.DocumentNotWritten {
				t.Error(got, err)
			}
		}},
		"a change whose withdrawal failed": {true, func(t *testing.T, s *Service, w *world) {
			w.withdraw = errPort
			outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Done, "SETTINGS_SAVED_ACCESS_HELD")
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
		writer := StopWriter{
			Settings: s,
			Rule: func(d *document.Object) (*document.Object, error) {
				return d.With("revision", d.Count("revision")+1).With("setup.connect.configured", false), nil
			},
			Current: func() bool { return true },
			Admit:   func(context.Context, journal.StopSettingsPlan) error { return nil },
		}
		result, err := writer.Stop(ctx, StopCommand{
			Selection: rules.Selection{EffectID: "e", ExpectedRevision: d.Count("revision"), ExpectedDigest: rules.DocumentDigest(d),
				ComputerGeneration: d.Count("computer.generation"), ConnectorGeneration: 1, ConsentDigest: rules.ConsentDigest(d)},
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
			return replace(t, s, ReplaceCommand{Expected: expected, Next: pending(), Invalidate: true}).Publication == rules.DocumentCommitted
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

// A settled state is behind the write that has the turn, and behind one that
// was never read back.
func TestASettledStateIsBehindWhatIsUnderWay(t *testing.T) {
	ctx := context.Background()
	settled := func(s *Service, ctx context.Context) *SettledResult {
		result, err := s.Settled(ctx, SettledQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	s, w := open(t, verified(t))
	w.on = map[string]func(){}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	w.on["saved"] = func() {
		if settled(s, ended).Settled {
			t.Error("settled beside a write")
		}
	}
	w.loads = 2
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Unknown, "SETTINGS_WRITE_FAILED")
	w.loads = 1
	if got := settled(s, ctx); got.Settled || excludes(got.Document) {
		t.Fatal("settled over a write never read back")
	}
	if got := settled(s, ctx); !got.Settled || !excludes(got.Document) {
		t.Fatal("the file read now is not the settled state")
	}
}

// The write of a change which takes access away with no stop confirmed is told
// so through its context.
func TestAWriteToldThatNothingStoppedKeepsTheConnection(t *testing.T) {
	first := verified(t)
	runtime, err := document.Decode([]byte(`{"state":"ready","runtimeGeneration":"` + strings.Repeat("b", 64) +
		`","computerGeneration":1,"buildId":"` + strings.Repeat("c", 64) + `","observedAt":"2026-10-04T09:00:00.000Z","connectorGeneration":` +
		strconv.FormatUint(first.Count("connectors.secureMcp.generation"), 10) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := document.Parse(first.With("connectors.secureMcp.runtime", runtime))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := open(t, saved)
	removal := ChangeCommand{Rule: rules.Ruled(func(state rules.State) (rules.Delta, error) {
		return rules.Remove(state, folderID)
	})}
	result, err := s.Change(context.WithValue(context.Background(), capability.NothingStopped{}, true), removal)
	if err != nil || result.Status != Done || result.Document.Text("connectors.secureMcp.runtime.state") != "outcome_unknown" {
		t.Fatal(err, result.Outcome)
	}
}

// holds is the authority as Restore takes it: free unless a change or a stop
// has it, and counted while it is held.
type holds struct {
	taken        bool
	held, asking int
}

func (h *holds) Hold(context.Context) (func(), bool) {
	h.asking++
	if h.taken {
		return nil, false
	}
	h.held++
	return func() { h.held-- }, true
}

func restore(t *testing.T, s *Service, h *holds) Outcome {
	t.Helper()
	s.deps.Hold = h.Hold
	result, err := s.Restore(context.Background(), RestoreCommand{})
	if err != nil || h.held != 0 {
		t.Fatal(err, h.held)
	}
	return result.Outcome
}

// unreadBack makes a change that moves the approval and whose first failures
// readings fail: the readback, and with two also the reading after it.
func unreadBack(t *testing.T, s *Service, w *world, failures int) {
	t.Helper()
	w.loads = failures
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Unknown, "SETTINGS_WRITE_FAILED")
	if w.served || w.order() != "withdraw save" {
		t.Fatal("the approval is not withdrawn")
	}
}

// Nothing about the rights changed with a failed readback, so the next reading
// of the file publishes the approval of the document it shows, once.
func TestAnApprovalLeftByAFailedReadbackIsPublishedByTheNextRead(t *testing.T) {
	for name, failures := range map[string]int{"the file was read again": 1, "the file was not read again": 2} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			unreadBack(t, s, w, failures)
			h := &holds{}
			// The file still cannot be read: nothing is served or written.
			w.loads = 1
			outcome(t, restore(t, s, h), Refused, "SETTINGS_READ_FAILED")
			if w.served || w.order() != "" {
				t.Fatal("served before the file was read")
			}
			before, _ := s.Snapshot(t.Context(), SnapshotQuery{})
			w.on = map[string]func(){"withdraw": func() {
				if h.held != 1 {
					t.Error("published without the authority")
				}
			}}
			got := restore(t, s, h)
			outcome(t, got, Done, "")
			if w.order() != "withdraw publish" || !excludes(w.published) || !w.served || got.Served.Kind != rules.ServedGranted ||
				got.Sequence <= before.Sequence || !excludes(got.Document) {
				t.Fatalf("%+v", got)
			}
			// Nothing is owed any more: the file is not read and nothing is asked.
			w.on = map[string]func(){"load": func() { t.Error("read again") }}
			outcome(t, restore(t, s, h), Done, "")
			// Only the restore that found the file readable took the authority.
			if w.order() != "" || h.asking != 1 {
				t.Fatal("asked again", h.asking)
			}
		})
	}
}

// What is published is what the file says when it is read.
func TestAReadThatShowsAnotherDocumentPublishesThatOne(t *testing.T) {
	s, w := open(t, verified(t))
	unreadBack(t, s, w, 2)
	w.file = w.file.With("revision", uint64(9))
	outcome(t, restore(t, s, &holds{}), Done, "")
	if w.order() != "withdraw publish" || w.published.Count("revision") != 9 {
		t.Fatal(w.published.Count("revision"))
	}
}

// A change or a stop that holds the authority is not published beside: nothing
// is adopted, shown or served.
func TestNothingIsPublishedWhileTheAuthorityIsHeld(t *testing.T) {
	s, w := open(t, verified(t))
	unreadBack(t, s, w, 1)
	h := &holds{taken: true}
	before, _ := s.Snapshot(t.Context(), SnapshotQuery{})
	outcome(t, restore(t, s, h), Refused, "AUTHORITY_CHANGE_IN_PROGRESS")
	s.deps.Hold = nil
	if got, err := s.Restore(t.Context(), RestoreCommand{}); err != nil || got.Status != Refused {
		t.Fatal("published without a way to take the authority", got, err)
	}
	if after, _ := s.Snapshot(t.Context(), SnapshotQuery{}); w.order() != "" || w.served || after.Sequence != before.Sequence {
		t.Fatal("published")
	}
	h.taken = false
	outcome(t, restore(t, s, h), Done, "")
	if w.order() != "withdraw publish" {
		t.Fatal("not published once the authority was free")
	}
}

// The publication has its own limit: a window that stops waiting is no failed
// serving call.
func TestARestoreOutlivesTheReadThatAskedForIt(t *testing.T) {
	s, w := open(t, verified(t))
	unreadBack(t, s, w, 1)
	ctx, leave := context.WithCancel(context.Background())
	leave()
	got, err := s.Restore(ctx, RestoreCommand{})
	if err != nil || got.Status != Done || !w.served || w.fenced.Load() {
		t.Fatal(got, err)
	}
}

// Only an approval that was withdrawn for a write and never published is owed.
func TestWhatLeavesNoApprovalOwed(t *testing.T) {
	for name, act := range map[string]func(*testing.T, *Service, *world){
		"a change that was read back": func(t *testing.T, s *Service, _ *world) {
			outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Done, "")
		},
		"a readback of a change that moved no approval": func(t *testing.T, s *Service, w *world) {
			w.loads = 1
			outcome(t, change(t, s, ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) {
				return d.With("revision", d.Count("revision")+1).With("general.openAtLaunch", "computer"), nil
			}}), Unknown, "SETTINGS_WRITE_FAILED")
		},
		// A serving call may have taken effect: it is not made again.
		"a publication that failed": func(t *testing.T, s *Service, w *world) {
			s.deps.Delivery = false
			w.publish = errPort
			outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Unknown, "SETTINGS_WRITE_FAILED")
			w.publish = nil
		},
		"a publication asked since": func(t *testing.T, s *Service, w *world) {
			unreadBack(t, s, w, 1)
			if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Done {
				t.Fatal(got, err)
			}
		},
		// The call may have taken effect.
		"a withdrawal that failed": func(t *testing.T, s *Service, w *world) {
			s.deps.Delivery = false
			w.withdraw = errPort
			outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Done, "SETTINGS_SAVED_ACCESS_HELD")
			w.withdraw = nil
		},
		"a lost writer": func(t *testing.T, s *Service, w *world) {
			unreadBack(t, s, w, 1)
			if got, err := s.Cut(t.Context(), CutCommand{}); err != nil || got.Status != Done {
				t.Fatal(got, err)
			}
		},
		"a retiring owner": func(t *testing.T, s *Service, w *world) {
			unreadBack(t, s, w, 1)
			if _, err := s.Quiesce(t.Context(), QuiesceCommand{}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			act(t, s, w)
			w.asked = nil
			h := &holds{}
			w.on = map[string]func(){"load": func() { t.Error("read") }}
			outcome(t, restore(t, s, h), Done, "")
			if w.order() != "" || h.asking != 0 {
				t.Fatal("something was asked")
			}
		})
	}
}

// A change that withdrew, wrote nothing and would have taken no right away
// leaves the approval that was owed still owed.
func TestARefusedChangeKeepsTheApprovalOwed(t *testing.T) {
	s, w := open(t, verified(t))
	unreadBack(t, s, w, 1)
	w.save = errPort
	outcome(t, change(t, s, ChangeCommand{Edit: allowing("write")}), Refused, "SETTINGS_WRITE_FAILED")
	w.save, w.asked = nil, nil
	outcome(t, restore(t, s, &holds{}), Done, "")
	if w.order() != "withdraw publish" || !excludes(w.published) {
		t.Fatal("not published")
	}
}

// One attempt is made. A restore whose serving call failed leaves nothing owed,
// so that no window's asking repeats it.
func TestAFailedRestoreIsNotMadeAgain(t *testing.T) {
	s, w := open(t, verified(t))
	s.deps.Delivery = false
	unreadBack(t, s, w, 1)
	w.withdraw = errPort
	outcome(t, restore(t, s, &holds{}), Unknown, "SETTINGS_UNAVAILABLE")
	w.withdraw, w.asked = nil, nil
	outcome(t, restore(t, s, &holds{}), Done, "")
	if w.order() != "" || w.served {
		t.Fatal("asked again")
	}
}

// Whatever ended a write that had withdrawn the approval without publishing
// one, the next reading of the file publishes what the file holds.
func TestAWriteThatPublishedNothingLeavesTheApprovalOwed(t *testing.T) {
	refused := func(t *testing.T, s *Service, w *world, command ChangeCommand) {
		command.Edit = allowing("write")
		outcome(t, change(t, s, command), Refused, "SETTINGS_WRITE_FAILED")
	}
	for name, write := range map[string]func(*testing.T, *Service, *world){
		"a write the file refused": func(t *testing.T, s *Service, w *world) {
			w.save = errPort
			refused(t, s, w, ChangeCommand{})
		},
		"a fence of the write that refused": func(t *testing.T, s *Service, w *world) {
			refused(t, s, w, ChangeCommand{Admit: func() bool { return false }})
		},
		"a write submitted and reported failed": func(t *testing.T, s *Service, w *world) {
			w.submit = errPort
			outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Unknown, "SETTINGS_WRITE_FAILED")
		},
		"a replacement the file refused": func(t *testing.T, s *Service, w *world) {
			expected := slot(t, s)
			w.save, w.moved = errPort, true
			if got := replace(t, s, ReplaceCommand{Expected: expected, Next: pending()}); got.Publication != rules.DocumentNotWritten {
				t.Fatal(got.Publication)
			}
		},
		"a replacement whose caller left": func(t *testing.T, s *Service, w *world) {
			expected := slot(t, s)
			ctx, leave := context.WithCancel(context.Background())
			w.moved = true
			w.on = map[string]func(){"withdraw": leave}
			got, err := s.Replace(ctx, ReplaceCommand{Scope: scope, Expected: expected, Next: pending()})
			if err != nil || got.Publication != rules.DocumentNotWritten {
				t.Fatal(got, err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			write(t, s, w)
			if w.served {
				t.Fatal("the approval was not withdrawn")
			}
			w.save, w.submit, w.asked = nil, nil, nil
			outcome(t, restore(t, s, &holds{}), Done, "")
			if w.order() != "withdraw publish" || !w.served || !document.Same(w.published, w.file) {
				t.Fatal("not published")
			}
		})
	}
}

// A publication that the volume does not take ends publishing until a restart,
// so none is tried while it takes no write, and nothing new is shown: a window
// waiting for the next state is not woken to ask again.
func TestNothingIsTriedWhileTheVolumeTakesNoPublication(t *testing.T) {
	s, w := open(t, verified(t))
	w.save = errPort
	outcome(t, change(t, s, ChangeCommand{Edit: allowing("write")}), Refused, "SETTINGS_WRITE_FAILED")
	w.save, w.full, w.asked = nil, errPort, nil
	before, _ := s.Snapshot(t.Context(), SnapshotQuery{})
	outcome(t, restore(t, s, &holds{}), Refused, "SETTINGS_WRITE_FAILED")
	w.now = w.now.Add(roomRetry)
	outcome(t, restore(t, s, &holds{}), Refused, "SETTINGS_WRITE_FAILED")
	after, _ := s.Snapshot(t.Context(), SnapshotQuery{})
	if w.order() != "" || w.served || after.Sequence != before.Sequence {
		t.Fatal("tried, or a new state was shown", before.Sequence, after.Sequence)
	}
	w.full = nil
	// The volume is not asked again at once, only after a while.
	w.on = map[string]func(){"room": func() { t.Error("asked at once") }}
	w.now = w.now.Add(roomRetry - time.Millisecond)
	outcome(t, restore(t, s, &holds{}), Done, "")
	w.on = nil
	w.now = w.now.Add(time.Millisecond)
	outcome(t, restore(t, s, &holds{}), Done, "")
	if w.order() != "withdraw publish" || !w.served {
		t.Fatal("not published once there was room")
	}
}

// allowing sets what the one folder allows.
func allowing(allowed string) func(*document.Object) (*document.Object, error) {
	return func(d *document.Object) (*document.Object, error) {
		folder, _ := d.List("computer.workspaces")[0].(*document.Object)
		return d.With("revision", d.Count("revision")+1).With("computer.workspaces", []any{folder.With("access", allowed)}), nil
	}
}

// A refused change that would have taken a right away is not undone by serving
// what the file still holds: the approval stays withdrawn, also over a later
// refused change, until a write succeeds or the approval is asked for.
func TestARefusedNarrowingIsNotServedAgain(t *testing.T) {
	folder := func(path string, value any) func(*document.Object) (*document.Object, error) {
		return func(d *document.Object) (*document.Object, error) {
			held, _ := d.List("computer.workspaces")[0].(*document.Object)
			return d.With("revision", d.Count("revision")+1).With("computer.workspaces", []any{held.With(path, value)}), nil
		}
	}
	at := func(path string, value any) func(*document.Object) (*document.Object, error) {
		return func(d *document.Object) (*document.Object, error) {
			return d.With("revision", d.Count("revision")+1).With(path, value), nil
		}
	}
	writable := verified(t)
	written, err := allowing("write")(writable)
	if err != nil {
		t.Fatal(err)
	}
	routed := verified(t).With("nativeHosts.taskRoute", route(t, "1"))
	for name, row := range map[string]struct {
		saved  *document.Object
		change func(*document.Object) (*document.Object, error)
		// moved says the change moves what running Tasks were given.
		moved bool
	}{
		"a folder gone": {verified(t), func(d *document.Object) (*document.Object, error) {
			return d.With("revision", d.Count("revision")+1).With("computer.workspaces", []any{}).
				With("setup.computer.verified", nil).With("setup.computer.reachable", "unknown"), nil
		}, false},
		"read for write":   {written, allowing("read"), false},
		"a new exclusion":  {verified(t), folder("excludedPaths", []any{"/a/b"}), false},
		"an unknown mark":  {verified(t), at("setup.computer.outcomeUnknown", true), false},
		"a changed folder": {verified(t), folder("accessCheck", nil), false},
		"commands off":     {verified(t), at("computer.commands", "none"), false},
		"Tasks off":        {routed, rules.ClearRoute, true},
		"another route":    {routed, at("nativeHosts.taskRoute", route(t, "2")), true},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, row.saved)
			w.moved = row.moved
			w.save = errPort
			outcome(t, change(t, s, ChangeCommand{Edit: row.change}), Refused, "SETTINGS_WRITE_FAILED")
			w.save, w.asked = nil, nil
			// It stays unpublished, so no connector is started over it, and the
			// file is not read again for it.
			if got, err := s.Restore(t.Context(), RestoreCommand{}); err != nil || got.Status != Done || !got.Owed || w.order() != "" || w.served {
				t.Fatal("served what the refused change would have taken away", got, err)
			}
			w.on = map[string]func(){"load": func() { t.Error("read again") }}
			outcome(t, restore(t, s, &holds{}), Done, "")
			w.on = nil
			// A change that widens, refused too, does not bring it back.
			w.save = errPort
			outcome(t, change(t, s, ChangeCommand{Edit: at("general.openAtLaunch", "computer")}), Refused, "SETTINGS_WRITE_FAILED")
			w.moved = true
			outcome(t, change(t, s, ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) { return d, nil }}), Refused, "SETTINGS_WRITE_FAILED")
			w.save, w.moved, w.asked = nil, row.moved, nil
			outcome(t, restore(t, s, &holds{}), Done, "")
			if w.order() != "" || w.served {
				t.Fatal("served after a later refused change")
			}
			// The same change once the disk takes it.
			outcome(t, change(t, s, ChangeCommand{Edit: row.change}), Done, "")
			if w.order() != "withdraw save publish" || !w.served {
				t.Fatal("not published by the write that succeeded")
			}
		})
	}
}

// A publication that is asked for, as before a Task is prepared, is no write of
// the owner: it publishes nothing that is held back.
func TestAnAskedPublicationKeepsARefusedNarrowingHeld(t *testing.T) {
	s, w := open(t, verified(t))
	w.save = errPort
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Refused, "SETTINGS_WRITE_FAILED")
	w.save, w.asked = nil, nil
	if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Refused || w.order() != "" || w.served {
		t.Fatal(got, err)
	}
	owners(t, s, w)
}

// opensComputer is a write that is about no access.
func opensComputer(d *document.Object) (*document.Object, error) {
	return d.With("revision", d.Count("revision")+1).With("general.openAtLaunch", "computer"), nil
}

// The state says that a refused narrowing is held, for as long as it is, and the
// next engine is told: it withdraws what the last one may have left published,
// and goes on until the owner keeps what is saved.
func TestTheNextEngineKeepsARefusedNarrowingHeld(t *testing.T) {
	saved := verified(t)
	s, w := open(t, saved)
	outcome(t, change(t, s, ChangeCommand{Edit: opensComputer}), Done, "")
	w.save = errPort
	got := change(t, s, ChangeCommand{Edit: narrow})
	outcome(t, got, Refused, "SETTINGS_WRITE_FAILED")
	if shown, err := s.Snapshot(t.Context(), SnapshotQuery{}); err != nil || !got.Withheld || !shown.Withheld || shown.Sequence != got.Sequence {
		t.Fatal("not said", got, shown, err)
	}

	for name, on := range map[string]error{"": nil, "a Stop is pending": errStop} {
		next, w := open(t, saved)
		w.withdraw, w.restricted = on, on != nil
		if _, err := next.Withhold(t.Context(), WithholdCommand{Unknown: true}); err != nil {
			t.Fatal(err)
		}
		first, err := next.Publish(t.Context(), PublishCommand{})
		if err != nil || first.Status != Refused || !first.Withheld || w.served {
			t.Fatal(name, first, err)
		}
		w.withdraw, w.restricted = nil, false
		for range 2 {
			if got, err := next.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Refused || !got.Withheld {
				t.Fatal(name, got, err)
			}
		}
		if order := w.order(); order != "withdraw" {
			t.Fatal(name, "withdrawn once:", order)
		}
		outcome(t, restore(t, next, &holds{}), Done, "")
		outcome(t, change(t, next, ChangeCommand{Edit: opensComputer}), Done, "")
		if w.served {
			t.Fatal(name, "served by a write of Farol")
		}
		w.asked = nil
		owners(t, next, w)
		if shown, err := next.Snapshot(t.Context(), SnapshotQuery{}); err != nil || shown.Withheld {
			t.Fatal(name, "still said after the owner's write", err)
		}
	}
}

// A narrowing that was saved is no longer to be held, published or not: the next
// engine publishes the file.
func TestASavedNarrowingIsNotWithheld(t *testing.T) {
	s, w := open(t, verified(t))
	w.withdraw = errPort
	if got := change(t, s, ChangeCommand{Edit: narrow}); got.Status != Done || got.Held == "" || got.Withheld {
		t.Fatal(got)
	}
}

// A write Farol makes itself is saved, and publishes nothing of what a refused
// write was to take away.
func TestFarolsOwnWriteKeepsARefusedNarrowingHeld(t *testing.T) {
	removed := func(d *document.Object) (*document.Object, error) {
		return d.With("revision", d.Count("revision")+1).With("computer.workspaces", []any{}).
			With("setup.computer.verified", nil).With("setup.computer.reachable", "unknown"), nil
	}
	for name, row := range map[string]struct {
		write func(*testing.T, *Service)
		order string
	}{
		"a folder check": {func(t *testing.T, s *Service) {
			outcome(t, change(t, s, ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) {
				held, _ := d.List("computer.workspaces")[0].(*document.Object)
				return d.With("revision", d.Count("revision")+1).With("computer.workspaces", []any{held.With("accessCheck", nil)}), nil
			}}), Done, "")
		}, "withdraw save"},
		"an edit delivery": {func(t *testing.T, s *Service) {
			got := replace(t, s, ReplaceCommand{Expected: slot(t, s), Next: pending(), Invalidate: true})
			if got.Publication != rules.DocumentCommitted {
				t.Fatal(got.Publication)
			}
		}, "lease withdraw save"},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			w.save = errPort
			outcome(t, change(t, s, ChangeCommand{Edit: removed}), Refused, "SETTINGS_WRITE_FAILED")
			w.save, w.asked = nil, nil
			row.write(t, s)
			if order := w.order(); order != row.order || w.served {
				t.Fatal("served what the refused removal would have taken away", order, w.served)
			}
			got, err := s.Restore(t.Context(), RestoreCommand{})
			if err != nil || !got.Owed || w.served {
				t.Fatal("restored", got, err)
			}
			w.asked = nil
			owners(t, s, w)
		})
	}
}

// owners is the owner's word that the saved settings are what he wants: it
// publishes what is held back, also for a rule that would otherwise write nothing.
func owners(t *testing.T, s *Service, w *world) {
	t.Helper()
	got, err := s.Change(ByOwner(t.Context()), ChangeCommand{SkipUnchanged: true, Keep: true,
		Rule: func(d *document.Object) (*document.Object, error) { return d, nil }})
	if err != nil || got.Status != Done {
		t.Fatal(got, err)
	}
	if order := w.order(); order != "withdraw save publish" || !w.served {
		t.Fatal("not published for the owner's write", order)
	}
}

// route is a saved Task route of the checked folder.
func route(t *testing.T, project string) *document.Object {
	t.Helper()
	value, err := document.Decode([]byte(`{"transport":"codex-shared-proxy/v1","socketPath":"/opt/codex.sock",
		"expectedCodexHome":"/opt/home","workspaceId":"` + folderID + `","projectId":"00000000-0000-4000-8000-00000000000` + project + `",
		"projectRoot":"/a","projectIdentity":{"device":"1","inode":"2"},"gitCommonDirectory":"/a/.git",
		"execution":{"sandbox":"read-only","approvalPolicy":"on-request"},"harness":"codex","computerGeneration":1,
		"hostGeneration":1,"approvedAt":"2026-10-04T09:00:00.000Z","expiresAt":1791104400000}`))
	if err != nil {
		t.Fatal(err)
	}
	return value.(*document.Object)
}

// A Stop left unfinished refuses every withdrawal. That is no doubt about the
// document: a delivering writer keeps it, serves nothing and writes nothing that
// would move the approval. What a write refused meanwhile was to take away
// stays held once the Stop is released, until the owner settles it.
func TestAWithdrawalRefusedByAStopLeavesTheSettingsReadable(t *testing.T) {
	saved := verified(t)
	s, w := open(t, saved)
	w.withdraw, w.restricted = errStop, true
	refusedPublication := func() {
		t.Helper()
		got, err := s.Publish(t.Context(), PublishCommand{})
		if err != nil || got.Status != Refused || got.Code != codeAuthority || got.Document == nil || got.Served.Kind != rules.ServedNone {
			t.Fatalf("%+v %v", got, err)
		}
	}
	refusedPublication()
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Refused, "SETTINGS_WRITE_FAILED")
	got := replace(t, s, ReplaceCommand{Expected: slot(t, s), Next: pending(), Invalidate: true})
	if got.Publication != rules.DocumentNotWritten {
		t.Fatal(got.Publication)
	}
	refusedPublication()
	if w.fenced.Load() || !document.Same(w.file, saved) {
		t.Fatal("a refusal fenced the writer or wrote")
	}
	w.withdraw, w.restricted, w.asked = nil, false, nil
	if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Refused || w.order() != "" || w.served {
		t.Fatal("served what the refused narrowing was to take away", got, err)
	}
	owners(t, s, w)
}

// Each kind of write that a Stop refuses holds what it was to take away, by
// itself: the other ones do not run here. The refusal names the Stop, so one
// that is over before the refusal is judged changes nothing.
func TestEachWriteThatAStopRefusedStaysHeld(t *testing.T) {
	for name, write := range map[string]func(*testing.T, *Service){
		"a change": func(t *testing.T, s *Service) {
			outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Refused, "SETTINGS_WRITE_FAILED")
		},
		"an edit delivery": func(t *testing.T, s *Service) {
			got := replace(t, s, ReplaceCommand{Expected: slot(t, s), Next: pending(), Invalidate: true})
			if got.Publication != rules.DocumentNotWritten {
				t.Fatal(got.Publication)
			}
		},
	} {
		for when, pendingStill := range map[string]bool{"the Stop pending": true, "the Stop over since": false} {
			t.Run(name+", "+when, func(t *testing.T) {
				s, w := open(t, verified(t))
				w.withdraw, w.restricted = errStop, pendingStill
				write(t, s)
				if w.fenced.Load() {
					t.Fatal("a refusal by a Stop fenced the writer")
				}
				w.withdraw, w.restricted, w.asked = nil, false, nil
				if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Refused || w.served {
					t.Fatal("served what the refused write was to take away", got, err)
				}
				w.asked = nil
				owners(t, s, w)
			})
		}
	}
}

// With nothing refused but the publications themselves, the approval is served
// again once the Stop is released, and a restore makes it without being asked.
func TestAnApprovalThatOnlyAStopKeptBackIsOwed(t *testing.T) {
	for name, row := range map[string]struct {
		withdraw, publish error
		pending           bool
	}{
		"the withdrawal refused":                       {withdraw: errStop, pending: true},
		"the publication refused":                      {publish: errStop, pending: true},
		"the withdrawal refused, the Stop over since":  {withdraw: errStop},
		"the publication refused, the Stop over since": {publish: errStop},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			w.withdraw, w.publish, w.restricted = row.withdraw, row.publish, row.pending
			if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Code != codeAuthority {
				t.Fatalf("%+v %v", got, err)
			}
			w.withdraw, w.publish, w.restricted, w.asked = nil, nil, false, nil
			outcome(t, restore(t, s, &holds{}), Done, "")
			if w.order() != "withdraw publish" || !w.served {
				t.Fatal("not published", w.order())
			}
		})
	}
}

// A Stop can restrict for as long as this core lives, and the window asks all
// the time: the volume is not written while one is pending.
func TestNoVolumeIsAskedWhileAStopRestricts(t *testing.T) {
	s, w := open(t, verified(t))
	unreadBack(t, s, w, 1)
	w.restricted, w.asked = true, nil
	w.on = map[string]func(){"room": func() { t.Error("the volume was written") }}
	outcome(t, restore(t, s, &holds{taken: true}), Refused, "AUTHORITY_CHANGE_IN_PROGRESS")
	w.restricted, w.on = false, nil
	w.now = w.now.Add(roomRetry)
	outcome(t, restore(t, s, &holds{}), Done, "")
	if w.order() != "withdraw publish" {
		t.Fatal("not published once the Stop was over")
	}
}

// Admission marks the write of a change which only takes access away while a
// Stop restricts: it is saved, unpublished, and no publication gives more than
// it left. A marked write that gives access is refused as any other.
func TestAReductionIsSavedWhileAStopRestricts(t *testing.T) {
	marked := context.WithValue(context.Background(), capability.NothingStopped{}, true)
	written, err := allowing("write")(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	s, w := open(t, written)
	w.withdraw, w.restricted = errStop, true
	got, err := s.Change(marked, ChangeCommand{Edit: allowing("read")})
	if err != nil {
		t.Fatal(err)
	}
	folder := func(d *document.Object) string {
		held, _ := d.List("computer.workspaces")[0].(*document.Object)
		return held.Text("access")
	}
	if got.Status != Done || got.Served.Kind != rules.ServedNone || folder(w.file) != "read" || w.served || w.fenced.Load() {
		t.Fatal(got.Outcome, w.order())
	}
	got, err = s.Change(marked, ChangeCommand{Edit: allowing("write")})
	if err != nil || got.Status != Refused || folder(w.file) != "read" || w.served {
		t.Fatal("saved a wider document", got, err)
	}
	// A window's asking publishes nothing and shows no new state meanwhile.
	before, _ := s.Snapshot(t.Context(), SnapshotQuery{})
	w.asked = nil
	outcome(t, restore(t, s, &holds{}), Refused, "AUTHORITY_CHANGE_IN_PROGRESS")
	after, _ := s.Snapshot(t.Context(), SnapshotQuery{})
	if w.order() != "" || after.Sequence != before.Sequence {
		t.Fatal("tried, or a new state was shown", w.order())
	}
	w.withdraw, w.restricted = nil, false
	w.now = w.now.Add(roomRetry)
	outcome(t, restore(t, s, &holds{}), Done, "")
	if !w.served || folder(w.published) != "read" {
		t.Fatal("served other than what the file holds", w.order())
	}
}

// The owner's reduction that a Stop leaves unpublished is saved, and ends nothing
// of what an earlier refused one was to take away. His word for the saved
// settings does, and a publication once none restricts gives that document.
func TestTheOwnersWordUnderAStopEndsWhatWasHeld(t *testing.T) {
	marked := ByOwner(context.WithValue(context.Background(), capability.NothingStopped{}, true))
	written, err := allowing("write")(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	s, w := open(t, written)
	w.save = errPort
	outcome(t, change(t, s, ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) {
		held, _ := d.List("computer.workspaces")[0].(*document.Object)
		return d.With("revision", d.Count("revision")+1).
			With("computer.workspaces", []any{held.With("excludedPaths", []any{"/a/b"})}), nil
	}}), Refused, "SETTINGS_WRITE_FAILED")
	w.save, w.withdraw, w.restricted = nil, errStop, true
	got, err := s.Change(marked, ChangeCommand{Edit: allowing("read")})
	if err != nil || got.Status != Done || !got.Withheld {
		t.Fatal(got, err)
	}
	got, err = s.Change(marked, ChangeCommand{Keep: true, SkipUnchanged: true,
		Rule: func(d *document.Object) (*document.Object, error) { return d, nil }})
	if err != nil || got.Status != Done || got.Withheld {
		t.Fatal(got, err)
	}
	w.withdraw, w.restricted, w.asked = nil, false, nil
	outcome(t, restore(t, s, &holds{}), Done, "")
	if !w.served || !document.Same(w.published, w.file) {
		t.Fatal("what the owner confirmed stays unpublished", w.order())
	}
}

// failedWithdrawal is a writer whose store takes no withdrawal.
func failedWithdrawal(t *testing.T) (*Service, *world) {
	s, w := open(t, verified(t))
	w.served, w.withdraw, w.asked = true, errPort, nil
	return s, w
}

// What takes access away is saved whatever the withdrawal came to: the engine
// stops serving by itself, the answer says that it was not recorded, and nothing
// is published again by this engine.
func TestAReductionIsSavedWhereTheWithdrawalFails(t *testing.T) {
	s, w := failedWithdrawal(t)
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Done, "SETTINGS_SAVED_ACCESS_HELD")
	if order := w.order(); order != "withdraw hold save" || !excludes(w.file) || w.served || w.fenced.Load() {
		t.Fatal(order, excludes(w.file), w.served, w.fenced.Load())
	}
	// Nothing is asked of the authority again, also where it would now answer.
	w.withdraw = nil
	outcome(t, restore(t, s, &holds{}), Done, "")
	if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Refused {
		t.Fatal(got, err)
	}
	if order := w.order(); order != "" || w.served {
		t.Fatal(order, w.served)
	}
	// A further reduction is saved as the first, a widening is not.
	outcome(t, change(t, s, ChangeCommand{Edit: allowing("write")}), Refused, "SETTINGS_WRITE_FAILED")
	if order := w.order(); order != "" || !excludes(w.file) {
		t.Fatal(order)
	}
}

// Where not even the engine can say that it stopped serving, that is the answer.
func TestAHoldThatCannotBeProvenIsSaid(t *testing.T) {
	s, w := failedWithdrawal(t)
	w.hold = errPort
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Unknown, "SETTINGS_SAVED_ACCESS_UNPROVEN")
	if order := w.order(); order != "withdraw hold save" || !excludes(w.file) {
		t.Fatal(order, excludes(w.file))
	}
}

// A reduction that the file does not take is not saved, and stays held.
func TestAReductionThatIsNotWrittenStaysHeld(t *testing.T) {
	s, w := failedWithdrawal(t)
	w.save = errPort
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Refused, "SETTINGS_WRITE_FAILED")
	if w.served || w.fenced.Load() {
		t.Fatal(w.served, w.fenced.Load())
	}
	w.save, w.withdraw, w.asked = nil, nil, nil
	outcome(t, restore(t, s, &holds{}), Done, "")
	if order := w.order(); order != "" || w.served {
		t.Fatal(order, w.served)
	}
}

// A widening is refused as before, and nothing old is served meanwhile. It does
// not cost the owner the reductions after it.
func TestAWideningWhoseWithdrawalFailsWritesNothing(t *testing.T) {
	s, w := failedWithdrawal(t)
	outcome(t, change(t, s, ChangeCommand{Edit: allowing("write")}), Unknown, "SETTINGS_WRITE_FAILED")
	if order := w.order(); order != "withdraw hold" || w.served {
		t.Fatal(order, w.served)
	}
	outcome(t, change(t, s, ChangeCommand{Edit: narrow}), Done, "SETTINGS_SAVED_ACCESS_HELD")
	if order := w.order(); order != "save" || !excludes(w.file) {
		t.Fatal(order)
	}
}

// A write which takes nothing away is no reduction: over a failed withdrawal it
// is refused as one that gives access.
func TestAWriteThatTakesNothingIsNotSavedOverAFailedWithdrawal(t *testing.T) {
	s, w := failedWithdrawal(t)
	w.moved = true
	rename := func(d *document.Object) (*document.Object, error) {
		return d.With("revision", d.Count("revision")+1).With("general.openAtLaunch", "computer"), nil
	}
	outcome(t, change(t, s, ChangeCommand{Edit: rename}), Unknown, "SETTINGS_WRITE_FAILED")
	if order := w.order(); order != "withdraw hold" || w.served {
		t.Fatal(order, w.served)
	}
}

// codexAt is a check of the Codex file at path, as the owner's choice saves it.
func codexAt(path string) rules.Change {
	return rules.RecordHost(rules.Host{ExecutablePath: path, ExecutableSHA256: strings.Repeat("a", 64), Version: "1.2.3",
		Protocol: "codex-app-server/v2", SchemaSHA256: strings.Repeat("b", 64), BuildID: strings.Repeat("c", 64)},
		"2026-10-04T09:00:00.000Z")
}

func chosenCodex(t *testing.T) *document.Object {
	t.Helper()
	d, err := codexAt("/x/codex")(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Forgetting the chosen Codex takes a route to the owner's files and account
// away, with or without a Task route on it: it is saved over a failed
// withdrawal as the removal of a folder is. Another choice takes nothing.
func TestForgettingTheChosenCodexIsSavedWhereTheWithdrawalFails(t *testing.T) {
	for name, saved := range map[string]*document.Object{
		"alone":              chosenCodex(t),
		"under a Task route": chosenCodex(t).With("nativeHosts.taskRoute", route(t, "1")),
	} {
		s, w := open(t, saved)
		w.served, w.withdraw, w.asked, w.moved = true, errPort, nil, true
		if name == "alone" {
			outcome(t, change(t, s, ChangeCommand{Edit: codexAt("/y/codex"), Host: true}), Unknown, "SETTINGS_WRITE_FAILED")
		}
		outcome(t, change(t, s, ChangeCommand{Edit: rules.ClearHost, Host: true}), Done, "SETTINGS_SAVED_ACCESS_HELD")
		if w.file.At("nativeHosts.codex") != nil || w.served || w.fenced.Load() {
			t.Error(name, w.file.At("nativeHosts.codex"), w.served, w.fenced.Load())
		}
	}
}

// What is held is said with every state until this core ends, once a reduction
// was saved over it and not before.
func TestTheStateSaysWhatIsHeld(t *testing.T) {
	for held, hold := range map[string]error{"SETTINGS_SAVED_ACCESS_HELD": nil, "SETTINGS_SAVED_ACCESS_UNPROVEN": errPort} {
		s, w := failedWithdrawal(t)
		w.hold = hold
		shown := func() string {
			t.Helper()
			got, err := s.Snapshot(t.Context(), SnapshotQuery{})
			if err != nil {
				t.Fatal(err)
			}
			return got.Held
		}
		if got := change(t, s, ChangeCommand{Edit: allowing("write")}); got.Held != "" || shown() != "" {
			t.Fatal(held, "said before anything was saved", got.Held)
		}
		if got := change(t, s, ChangeCommand{Edit: narrow}); got.Held != held || shown() != held {
			t.Fatal(held, got.Held, shown())
		}
		// Neither a later refusal nor a publication that is asked ends it.
		if got := change(t, s, ChangeCommand{Edit: allowing("write")}); got.Status == Done || got.Held != held {
			t.Fatal(held, got.Status, got.Held)
		}
		if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || got.Held != held || shown() != held {
			t.Fatal(held, got, err)
		}
	}
}

// What only takes away is read in the document where the approvals cannot say
// it, and what changes something published beside them is no reduction.
func TestWhatCountsAsTakenOverAFailedWithdrawal(t *testing.T) {
	ruled := func(rule func(rules.State) (rules.Delta, error)) func(*document.Object) (*document.Object, error) {
		return rules.Ruled(rule)
	}
	removal := ruled(func(s rules.State) (rules.Delta, error) { return rules.Remove(s, folderID) })
	readOnly := ruled(func(s rules.State) (rules.Delta, error) { return rules.SetAccess(s, folderID, authority.ReadAccess) })
	rename := ruled(func(s rules.State) (rules.Delta, error) { return rules.Rename(s, "Desk") })
	noCommands := ruled(func(s rules.State) (rules.Delta, error) { return rules.SetCommands(s, authority.NoCommands) })
	with := func(t *testing.T, edit func(folder *document.Object) *document.Object) *document.Object {
		d := verified(t)
		folder, _ := d.List("computer.workspaces")[0].(*document.Object)
		return d.With("computer.workspaces", []any{edit(folder)})
	}
	writable := func(t *testing.T) *document.Object {
		return with(t, func(f *document.Object) *document.Object { return f.With("access", "write") })
	}
	// A folder an old profile saved without its identity is in no approval.
	unidentified := func(t *testing.T) *document.Object {
		return with(t, func(f *document.Object) *document.Object {
			return f.With("access", "write").Without("rootIdentity").Without("accessCheck")
		}).With("setup.computer.verified", nil)
	}
	excluded := func(t *testing.T) *document.Object {
		paths := []any{}
		for n := range 33 {
			paths = append(paths, "/a/x"+strconv.Itoa(n))
		}
		return with(t, func(f *document.Object) *document.Object { return f.With("excludedPaths", paths) })
	}
	for name, row := range map[string]struct {
		saved func(*testing.T) *document.Object
		edit  func(*document.Object) (*document.Object, error)
		takes bool
	}{
		"a rename, which drops what the generation proved": {verified, rename, false},
		"another Codex file, which drops the route":        {routed, codexAt("/y/codex"), false},
		"a folder without identity removed":                {unidentified, removal, true},
		"a folder without identity made read only":         {unidentified, readOnly, true},
		"a folder under more exclusions than one holds":    {excluded, removal, true},
		"commands off with no folder left": {func(t *testing.T) *document.Object {
			return verified(t).With("computer.workspaces", []any{}).With("setup.computer.verified", nil)
		}, noCommands, true},
		"read only": {writable, readOnly, true},
	} {
		s, w := open(t, row.saved(t))
		w.served, w.withdraw, w.asked, w.moved = true, errPort, nil, true
		got := change(t, s, ChangeCommand{Edit: row.edit})
		want, code, order := Unknown, "SETTINGS_WRITE_FAILED", "withdraw hold"
		if row.takes {
			want, code, order = Done, "SETTINGS_SAVED_ACCESS_HELD", "withdraw hold save"
		}
		if asked := w.order(); got.Status != want || got.Code != code || asked != order {
			t.Error(name, got.Status, got.Code, asked)
		}
	}
}

// The same reduction asked again finds the file holding it: it is answered as
// it was, and nothing is asked of the authority.
func TestAReductionAskedAgainIsAnsweredAsHeld(t *testing.T) {
	for code, hold := range map[string]error{"SETTINGS_SAVED_ACCESS_HELD": nil, "SETTINGS_SAVED_ACCESS_UNPROVEN": errPort} {
		d := verified(t)
		folder, _ := d.List("computer.workspaces")[0].(*document.Object)
		s, w := open(t, d.With("computer.workspaces", []any{folder.With("access", "write")}))
		w.served, w.withdraw, w.asked, w.hold = true, errPort, nil, hold
		status := Done
		if hold != nil {
			status = Unknown
		}
		readOnly := rules.Ruled(func(s rules.State) (rules.Delta, error) {
			return rules.SetAccess(s, folderID, authority.ReadAccess)
		})
		press := func() Outcome {
			t.Helper()
			result, err := s.Change(ByOwner(t.Context()), ChangeCommand{Edit: readOnly})
			if err != nil {
				t.Fatal(err)
			}
			return result.Outcome
		}
		outcome(t, press(), status, code)
		if order := w.order(); order != "withdraw hold save" {
			t.Fatal(code, order)
		}
		outcome(t, press(), status, code)
		if order := w.order(); strings.Contains(order, "withdraw") || strings.Contains(order, "hold") {
			t.Fatal(code, order)
		}
		outcome(t, change(t, s, ChangeCommand{Edit: allowing("write")}), Refused, "SETTINGS_WRITE_FAILED")
	}
}

// A publication asked for is made under the authority, and one that is refused
// withdraws nothing. What the lost engine left open is withheld all the same, before
// the refusal.
func TestAPublicationIsMadeUnderTheAuthority(t *testing.T) {
	held, refusal := false, "CONNECTOR_STOP_REQUIRED"
	s, w := open(t, verified(t))
	s.deps.Publication = func(context.Context) (func(), string) {
		if refusal != "" {
			return nil, refusal
		}
		held = true
		return func() {
			if order := w.order(); order != "withdraw publish" {
				t.Error("released before the publication", order)
			}
			held = false
		}, ""
	}
	publish := func(command PublishCommand) Outcome {
		t.Helper()
		result, err := s.Publish(t.Context(), command)
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	if got := publish(PublishCommand{}); got.Status != Refused || got.Code != refusal || got.Document == nil || w.order() != "" {
		t.Fatalf("a refused publication: %+v", got)
	}
	refusal = ""
	if got := publish(PublishCommand{}); got.Status != Done || held {
		t.Fatalf("a publication: %+v, held %v", got, held)
	}
	refusal = "CONNECTOR_STOP_REQUIRED"
	if got := publish(PublishCommand{Withheld: true}); got.Status != Refused || got.Code != refusal || !got.Withheld {
		t.Fatalf("a withheld publication: %+v", got)
	}
}

// A change without an answer comes as itself, and one that cannot be read, or is
// none that the authority applies, as a change nobody can name. A route change that
// an earlier engine left open reads no more, well formed as it is: what it was to
// give or take is unknown.
func TestWhatWasLeftOpenIsNamedWhereItCanBe(t *testing.T) {
	const id, at = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "2026-12-23T00:00:00.000Z"
	commands := Asked{Kind: "commands", Input: []byte(`{"commands":"none"}`)}
	left := PublishCommand{Unanswered: []Asked{commands}}.left()
	if left.Unknown || len(left.Changes) != 1 {
		t.Fatalf("a named change: %+v", left)
	}
	if next, err := left.Changes[0](verified(t).With("computer.commands", "verification")); err != nil || next.Text("computer.commands") != "none" {
		t.Fatal("not the change that was asked", err)
	}
	for _, odd := range []Asked{
		{Kind: "codexRoute", Input: []byte(`{"workspaceId":"` + id + `","transport":"codex-shared-proxy/v1","socketPath":"/s","expectedCodexHome":"/h","projectId":"` + id +
			`","projectRoot":"/p","projectIdentity":{"device":"1","inode":"2"},"gitCommonDirectory":"/p/.git","execution":{"sandbox":"read-only","approvalPolicy":"on-request"},` +
			`"harness":"codex","computerGeneration":1,"hostGeneration":1,"approvedAt":"` + at + `","expiresAt":1}`)},
		{Kind: "visitStep", Input: []byte(`{"step":"chatgpt"}`)},
		{Kind: "commands", Input: []byte(`{`)},
	} {
		if left := (PublishCommand{Unanswered: []Asked{commands, odd}}).left(); !left.Unknown || len(left.Changes) != 1 {
			t.Errorf("%s: %+v", odd.Kind, left)
		}
	}
	if left := (PublishCommand{}).left(); left.Unknown || len(left.Changes) != 0 {
		t.Error("something was left open", left)
	}
}

func TestPublicationReportsOnlyWhatRemains(t *testing.T) {
	read := Asked{Kind: "access", Input: []byte(`{"workspaceId":"` + folderID + `","access":"read"}`)}
	remove := Asked{Kind: "remove", Input: []byte(`{"workspaceId":"` + folderID + `"}`)}
	for name, row := range map[string]struct {
		asks []Asked
		want string
	}{
		"folder":        {[]Asked{remove}, "folder"},
		"writing":       {[]Asked{read}, "writing"},
		"once":          {[]Asked{read, remove, read}, "folder"},
		"gone":          {[]Asked{{Kind: "remove", Input: []byte(`{"workspaceId":"gone"}`)}}, ""},
		"unreadable":    {[]Asked{{Kind: "remove", Input: []byte("{")}}, ""},
		"also commands": {[]Asked{remove, {Kind: "commands", Input: []byte(`{"commands":"none"}`)}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			saved, err := allowing("write")(verified(t))
			if err != nil {
				t.Fatal(err)
			}
			s, _ := open(t, saved)
			result, err := s.Publish(t.Context(), PublishCommand{Unanswered: row.asks})
			if err != nil {
				t.Fatal(err)
			}
			if row.want == "" {
				if result.Stays != nil {
					t.Fatal(result.Stays)
				}
			} else if result.Stays == nil || result.Stays.Allowed != row.want || result.Stays.Folder != "A" {
				t.Fatalf("shown %+v", result.Stays)
			}
		})
	}
}

const removeSavedFolder = `{"kind":"computer.remove-workspace","workspaceId":"` + folderID + `"}`

func TestFailedPublicationKeepsAllEvidence(t *testing.T) {
	s, w := open(t, verified(t))
	s.deps.Publication = func(context.Context) (func(), string) { return nil, codeAuthority }
	for _, op := range []request.Operation{
		{ID: "attempt", Sent: 1, Engine: 1, Effect: request.Effect{Command: removeSavedFolder, Change: &authority.Change{Kind: "remove", Input: []byte(`{"workspaceId":"` + folderID + `"}`)}}},
		{ID: "bad", Sent: 1, Engine: 1, Effect: request.Effect{Command: removeSavedFolder, Change: &authority.Change{Kind: "remove", Input: []byte("{")}}},
	} {
		got, err := s.Publish(t.Context(), PublishCommand{Operations: []request.Operation{op}})
		if err != nil || got.Status != Refused || !got.Withheld || got.Code != codeAuthority || got.Settled != nil || got.Overflow || w.served {
			t.Fatalf("published or retired after refusal: %+v %v", got, err)
		}
	}
}

func TestPublicationKeepsAccessOffForAnUnreadableEntryOrOverflow(t *testing.T) {
	for name, command := range map[string]PublishCommand{
		"overflow":        {Withheld: true},
		"neither request": {Operations: []request.Operation{{ID: "unreadable", Engine: 1, Sent: 1}}},
		"unknown kind":    {Operations: []request.Operation{{ID: "odd", Engine: 1, Sent: 1, Effect: request.Effect{Command: `{"kind":"other"}`, Change: &authority.Change{Kind: "other", Input: []byte("{}")}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, verified(t))
			got, err := s.Publish(t.Context(), command)
			if err != nil || got.Status != Refused || !got.Withheld || got.Settled != nil || w.served || got.Stays != nil {
				t.Fatalf("granted: %+v %v", got, err)
			}
			again, err := s.Publish(t.Context(), PublishCommand{})
			if err != nil || !again.Withheld || w.served {
				t.Fatal("bare publication gave it back")
			}
		})
	}
}

func TestRecoveryRetainsTheUnreachedGuideStepAfterARename(t *testing.T) {
	stale := request.Operation{ID: "guide", Engine: 1, Sent: 1,
		Guide:   &guide.Request{OperationID: "guide", WorkspaceID: folderID, Generation: 1, Access: "read", Commands: "none"},
		Receipt: &request.Receipt{Answered: 2, Status: "done", Guide: &guide.Answer{OperationID: "guide", State: "changed", Step: "access"}}}
	rename := request.Operation{ID: "rename", Engine: 1, Sent: 3,
		Effect:  request.Effect{Command: `{"kind":"computer.rename","name":"desk"}`, Change: &authority.Change{Kind: "rename", Input: []byte(`{"name":"desk"}`)}},
		Receipt: &request.Receipt{Answered: 4, Status: "done", Withheld: new(false)}}
	// The stale guide saved only read access. The rename advanced the revision again.
	for _, level := range []string{"workspace", "none"} {
		saved := verified(t).With("computer.generation", 3).With("revision", 3).With("computer.name", "desk").With("computer.commands", level)
		s, w := open(t, saved)
		got, err := s.Publish(t.Context(), PublishCommand{Operations: []request.Operation{stale, rename}})
		if err != nil || got.Withheld != (level == "workspace") || w.served == got.Withheld || got.Stays != nil || got.Held != "" {
			t.Fatalf("saved %s: %+v %v", level, got, err)
		}
	}
}

func TestRecoveryOnlyLowersCommands(t *testing.T) {
	for _, via := range []string{"ordinary", "guide"} {
		for _, saved := range []string{"workspace", "verification", "none"} {
			t.Run(via+"/"+saved, func(t *testing.T) {
				op := request.Operation{ID: "lost", Engine: 1, Sent: 1}
				if via == "guide" {
					op.Guide = &guide.Request{OperationID: "lost", WorkspaceID: folderID, Commands: "verification", PreviousCommands: "workspace"}
				} else {
					op.Effect = request.Effect{Command: `{"kind":"computer.update-commands","commands":"verification"}`, Change: &authority.Change{Kind: "commands", Input: []byte(`{"commands":"verification"}`)}}
				}
				s, w := open(t, verified(t).With("computer.commands", saved))
				got, err := s.Publish(t.Context(), PublishCommand{Operations: []request.Operation{op}})
				if err != nil || got.Withheld != (saved == "workspace") || w.served == got.Withheld || got.Document.Text("computer.commands") != saved {
					t.Fatalf("%+v %v", got, err)
				}
			})
		}
	}
}

func TestKeepAfterEngineLossSettlesAConcurrentWithdrawal(t *testing.T) {
	withdraw := request.Operation{ID: "guide", Engine: 1, Sent: 1,
		Guide:   &guide.Request{OperationID: "guide", WorkspaceID: folderID, Commands: "none"},
		Receipt: &request.Receipt{Status: "done", Answered: 66, Guide: &guide.Answer{OperationID: "guide", State: "unknown", Step: "stop"}}}
	keep := request.Operation{ID: "keep", Engine: 1, Sent: 64,
		Effect:  request.Effect{Command: `{"kind":"computer.keep-settings"}`, Change: &authority.Change{Kind: "keep", Input: []byte("{}")}},
		Receipt: &request.Receipt{Status: "done", Answered: 65, Withheld: new(false)}}
	for _, compacted := range []bool{false, true} {
		c := PublishCommand{Operations: []request.Operation{withdraw, keep}}
		if compacted {
			c.Operations = []request.Operation{keep}
			c.Withheld = true
			c.Barrier = &request.Barrier{Engine: 1, Order: 1}
		}
		s, w := open(t, verified(t))
		first, err := s.Publish(t.Context(), c)
		if err != nil || !first.Withheld || w.served || first.Overflow || len(first.Settled) != 0 {
			t.Fatalf("concurrent keep (compacted %t): %+v %v", compacted, first, err)
		}
		later := keep
		later.ID, later.Engine, later.Sent = "later", 2, 67
		later.Receipt = &request.Receipt{Status: "done", Answered: 68, Withheld: new(false)}
		c.Operations = append(c.Operations, later)
		s, w = open(t, verified(t))
		next, err := s.Publish(t.Context(), c)
		if err != nil || next.Status != Done || next.Withheld || !w.served || next.Overflow != compacted || len(next.Settled) != len(c.Operations) {
			t.Fatalf("later keep (compacted %t): %+v %v", compacted, next, err)
		}
	}
}

func TestGrantOnlyUnsettledAdmissionAcrossReplacements(t *testing.T) {
	op := request.Operation{ID: "operation", Engine: 1, Sent: 1,
		Guide:   &guide.Request{OperationID: "operation", WorkspaceID: folderID, Access: "write", Commands: "workspace", PreviousCommands: "none", GitHistoryApproved: new(true)},
		Receipt: &request.Receipt{Status: "done", Answered: 2, Guide: &guide.Answer{OperationID: "operation", WorkspaceID: folderID, State: "unknown", Code: "SETTINGS_WRITE_FAILED"}}}
	s, w := open(t, verified(t))
	s.deps.Publication = func(context.Context) (func(), string) { return nil, codeAuthority }
	first, err := s.Publish(t.Context(), PublishCommand{Operations: []request.Operation{op}})
	if err != nil || first.Withheld || w.served || len(first.Settled) != 0 || first.Code != codeAuthority {
		t.Fatalf("first replacement: %+v %v", first, err)
	}
	keep := request.Operation{ID: "keep", Engine: 2, Sent: 3,
		Effect:  request.Effect{Command: `{"kind":"computer.keep-settings"}`, Change: &authority.Change{Kind: "keep", Input: []byte("{}")}},
		Receipt: &request.Receipt{Status: "done", Answered: 4, Withheld: new(false)}}
	s, w = open(t, verified(t))
	next, err := s.Publish(t.Context(), PublishCommand{Operations: []request.Operation{op, keep}})
	if err != nil || next.Status != Done || next.Withheld || !w.served || len(next.Settled) != 2 {
		t.Fatalf("second replacement: %+v %v", next, err)
	}
}

func TestUnansweredProtectedPolicyHoldsOnlyTheWiderDocument(t *testing.T) {
	op := request.Operation{ID: "policy", Sent: 1, Engine: 1, Effect: request.Effect{
		Command: `{"kind":"computer.update-file-policy","filePolicy":""}`,
		Change:  &authority.Change{Kind: "policy", Input: []byte(`{"filePolicy":""}`)}}}
	for _, policy := range []string{"approved-roots-v1", ""} {
		s, w := open(t, verified(t).With("computer.filePolicy", policy))
		got, err := s.Publish(t.Context(), PublishCommand{Operations: []request.Operation{op}})
		if err != nil || got.Withheld != (policy != "") || w.served == got.Withheld || got.Document.Text("computer.filePolicy") != policy {
			t.Fatalf("policy %q: %+v %v", policy, got, err)
		}
	}
}

func TestSavedExclusionsReplaceTheListAfterRefusedPublication(t *testing.T) {
	change := func(id, path string, engine, sent uint32) request.Operation {
		return request.Operation{ID: id, Engine: engine, Sent: sent, Effect: request.Effect{
			Command: `{"kind":"computer.update-exclusions","workspaceId":"` + folderID + `","excludedPaths":["` + path + `"]}`,
			Change:  &authority.Change{Kind: "exclude", Input: []byte(`{"workspaceId":"` + folderID + `","excludedPaths":["` + path + `"]}`)}}}
	}
	first := change("lost", "/a/a", 1, 1)
	s, w := open(t, verified(t))
	got, err := s.Publish(t.Context(), PublishCommand{Operations: []request.Operation{first}})
	if err != nil || got.Status != Refused || !got.Withheld || w.served || len(got.Settled) != 0 {
		t.Fatalf("first replacement: %+v %v", got, err)
	}
	second := change("saved", "/a/b", 2, 2)
	second.Receipt = &request.Receipt{Status: "done", Answered: 3, Withheld: new(false)}
	saved := verified(t)
	folder := saved.List("computer.workspaces")[0].(*document.Object)
	s, w = open(t, saved.With("computer.workspaces", []any{folder.With("excludedPaths", []any{"/a/b"})}))
	got, err = s.Publish(t.Context(), PublishCommand{Operations: []request.Operation{first, second}})
	if err != nil || got.Status != Done || got.Withheld || !w.served || len(got.Settled) != 2 {
		t.Fatalf("second replacement: %+v %v", got, err)
	}
}

func TestCrossedEvidenceCannotServeOrSettle(t *testing.T) {
	for name, effect := range map[string]request.Effect{
		"folder": {Command: removeSavedFolder, Change: &authority.Change{Kind: "remove", Input: []byte(`{"workspaceId":"other"}`)}},
		"right":  {Command: `{"kind":"computer.update-access","workspaceId":"` + folderID + `","access":"read"}`, Change: &authority.Change{Kind: "access", Input: []byte(`{"workspaceId":"` + folderID + `","access":"write"}`)}},
	} {
		s, w := open(t, verified(t))
		op := request.Operation{ID: "crossed", Engine: 1, Sent: 1, Effect: effect, Receipt: &request.Receipt{Status: "done", Answered: 2, Withheld: new(false)}}
		got, err := s.Publish(t.Context(), PublishCommand{Operations: []request.Operation{op}})
		if err != nil || !got.Withheld || got.Settled != nil || w.served || got.Stays != nil {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
}
