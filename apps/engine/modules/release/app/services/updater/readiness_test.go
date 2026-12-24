package updater

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	executionapp "github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

func TestClosedHelperJournalObservationAdmissionRefusals(t *testing.T) {
	op := release.Operation{ID: strings.Repeat("1", 32)}
	binding := release.JournalDirectory{Device: "1", Inode: "2", ParentDevice: "3", ParentInode: "4"}
	if _, writer := any(&journalObservation{}).(repo.JournalAdmission); writer {
		t.Fatal("observation admission impersonates the writer admission")
	}
	ctx := context.Background()
	t.Run("nil", func(t *testing.T) {
		for _, a := range []*journalObservation{nil, {}, {operation: op, binding: binding}} {
			if a.JournalGate() != nil || !a.JournalUnknown(op) || a.ReverifyHelperJournalObservation(ctx, op, binding) == nil {
				t.Fatal("unbound observation admission accepted")
			}
			a.RetainJournalUnknown(op) // Must not panic.
		}
	})
	t.Run("active-ended-and-mismatch", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		state := testState(state{request: requestCopy(f.captured), original: ctx, until: f.until, admission: closedHelperFixtureAdmission{f}})
		state.request = closedHelperRequestFixtureParsed(t)
		a := &journalObservation{helper: helper{state}, gate: &fakeGate{}, operation: op, binding: binding}
		if a.JournalGate() == nil || a.JournalUnknown(op) {
			t.Fatal("active scope refused")
		}
		if err := a.ReverifyHelperJournalObservation(ctx, op, binding); err != nil || f.checks != 1 {
			t.Fatal("active scope did not run its custody check", err, f.checks)
		}
		other := op
		other.ID = strings.Repeat("9", 32)
		moved := binding
		moved.Inode = "5"
		if a.ReverifyHelperJournalObservation(ctx, other, binding) == nil || a.ReverifyHelperJournalObservation(ctx, op, moved) == nil || !a.JournalUnknown(other) || f.checks != 1 {
			t.Fatal("mismatched operation or directory binding accepted")
		}
		state.end()
		if a.ReverifyHelperJournalObservation(ctx, op, binding) == nil || f.checks != 1 {
			t.Fatal("ended scope renewed custody authority")
		}
	})
	t.Run("retains-unknown", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		state := testState(state{request: closedHelperRequestFixtureParsed(t), original: ctx, until: f.until, admission: closedHelperFixtureAdmission{f}})
		a := &journalObservation{helper: helper{state}, gate: &fakeGate{}, operation: op, binding: binding}
		a.RetainJournalUnknown(op)
		if !a.JournalUnknown(op) || state.unknown() == nil {
			t.Fatal("journal uncertainty not retained")
		}
		if a.ReverifyHelperJournalObservation(ctx, op, binding) == nil || f.checks != 0 {
			t.Fatal("unknown scope performed native work")
		}
	})
}

type fakeGate struct{}

func (*fakeGate) Lock()   {}
func (*fakeGate) Unlock() {}

func closedHelperRequestFixtureParsed(t *testing.T) release.HelperRequest {
	t.Helper()
	f := newClosedHelperFixture(t)
	if err := f.run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	return requestCopy(f.captured)
}

func TestClosedHelperReadyRefusesUnboundInputs(t *testing.T) {
	m, err := executionapp.Milestones{}.New(context.Background(), closedHelperRequestFixtureParsed(t))
	if err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func() (capability.UpdaterReadiness, error){
		"nil-context": func() (capability.UpdaterReadiness, error) { return testService(nil).ready(nil, m, helper{}) },
		"nil-milestone": func() (capability.UpdaterReadiness, error) {
			return testService(nil).ready(context.Background(), nil, helper{})
		},
		"nil-state": func() (capability.UpdaterReadiness, error) {
			return testService(nil).ready(context.Background(), m, helper{})
		},
		"no-route": func() (capability.UpdaterReadiness, error) {
			return testService(nil).ready(context.Background(), m, helper{&state{}})
		},
	} {
		if ready, err := call(); ready != nil || err == nil {
			t.Fatal(name, "accepted unbound readiness inputs")
		}
	}
}

// observeInstallation is a symbolic installation whose Observe hands the
// callback no projection and reports what it was given.
type observeInstallation struct {
	client.UpdaterInstallation
	observed *client.UpdaterObservation
	err      error
}

func (i observeInstallation) Observe(_ context.Context, o client.UpdaterObservation, fn func(client.HelperInstallationObservation) error) error {
	*i.observed = o
	if i.err != nil {
		return i.err
	}
	return fn(nil)
}

// inspectMilestone is a symbolic Milestone whose Inspect reports err, or a
// readiness when err is nil.
type inspectMilestone struct {
	capability.UpdaterMilestone
	err    error
	before func()
}

func (m inspectMilestone) Inspect(context.Context, client.HelperInstallationObservation) (capability.UpdaterReadiness, error) {
	if m.before != nil {
		m.before()
	}
	if m.err != nil {
		return nil, m.err
	}
	return "ready", nil
}

// The production readiness seam observes over the scope's own files, bound
// and custody, records a clean Inspect refusal for the refused frame, and
// keeps every other failure and any sticky uncertainty unknown.
func TestReadyRecordsOnlyACleanInspectRefusal(t *testing.T) {
	request := closedHelperRequestFixtureParsed(t)
	binding := release.JournalDirectory{Device: "1", Inode: "2", ParentDevice: "3", ParentInode: "4"}
	clean := &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
	for _, tc := range []struct {
		name      string
		inspect   error
		observe   error
		sticky    bool
		refusal   bool
		ready     bool
		uncertain bool
	}{
		{name: "ready", ready: true},
		{name: "clean", inspect: clean, refusal: true},
		{name: "uncertain", inspect: &executionapp.Failure{Phase: "refused", Code: "operation_exists", Uncertain: true}},
		{name: "opaque", inspect: errors.New("private")},
		{name: "clean-after-sticky-uncertainty", inspect: clean, sticky: true},
		{name: "observe-failure", observe: errors.New("private observe")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			files := &recordFiles{binding: binding, bound: true}
			s := testState(state{files: files, request: request, original: context.Background(), until: f.until, admission: closedHelperFixtureAdmission{f}})
			h := helper{s}
			var observed client.UpdaterObservation
			service := testService(observeInstallation{observed: &observed, err: tc.observe})
			milestone := inspectMilestone{err: tc.inspect}
			if tc.sticky {
				milestone.before = func() { h.retainUnknown(errors.New("sticky")) }
			}
			ready, err := service.ready(context.Background(), milestone, h)
			if tc.observe == nil {
				operation, directory := operationOf(request)
				if observed.Files != files || observed.Binding != binding || observed.Operation != operation || observed.Directory != directory || !observed.Until.Equal(f.until) || observed.Admission == nil || observed.Reverify == nil || observed.Unknown == nil || observed.RetainUnknown == nil || !sameRequest(observed.Request, request) {
					t.Fatalf("observation not bound to the scope: %+v", observed)
				}
			}
			switch {
			case tc.ready:
				if err != nil || ready != "ready" {
					t.Fatal(ready, err)
				}
			case tc.refusal:
				record, ok := err.(*refusalRecord)
				if !ok || ready != nil || record.phase != "refused" || record.code != "operation_exists" {
					t.Fatalf("clean refusal not recorded: %v %#v", ready, err)
				}
			default:
				var outer *updaterdomain.Failure
				if ready != nil || !errors.As(err, &outer) {
					t.Fatalf("failure escaped classification: %v %#v", ready, err)
				}
				if _, isRecord := err.(*refusalRecord); isRecord {
					t.Fatal("an unclean failure was recorded as a refusal")
				}
			}
		})
	}
	// No borrowed operation directory is refused before any observation.
	var observed client.UpdaterObservation
	s := testState(state{files: &recordFiles{}, request: request})
	if ready, err := testService(observeInstallation{observed: &observed}).ready(context.Background(), inspectMilestone{}, helper{s}); ready != nil || err == nil || observed.Files != nil {
		t.Fatal("an unbound route set was observed", ready, err)
	}
}
