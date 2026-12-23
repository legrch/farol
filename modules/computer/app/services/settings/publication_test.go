package settings

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/document"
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
