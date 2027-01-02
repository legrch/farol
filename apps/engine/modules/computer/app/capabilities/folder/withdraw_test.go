package folder

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestVanishedFoldersAreWithdrawnInOneChange(t *testing.T) {
	w, s := opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.linked["/farol-folders/c"] = true
	result := withdraw(t, s, folder.Facts{})
	expect(t, connector.Outcome{
		Status: result.Status,
		Code:   result.Code,
	}, connector.RecordDone, "")
	if !result.Settled || !result.Withdrawn || result.Vanished != 2 || w.called("withdraw") != 1 ||
		!slices.Equal(result.Drifts, []folder.Drift{folder.Unmeasured}) {
		t.Fatalf("%+v %v", result, w.calls)
	}
}

func TestALaunchThatCannotWithdrawIsNotSettled(t *testing.T) {
	for name, one := range map[string]struct {
		facts   folder.Facts
		running bool
		code    string
	}{
		"quit":    {facts: folder.Facts{Closed: true}, code: folder.CodeAuthority},
		"running": {running: true, code: folder.CodeConnector},
	} {
		w, s := opened(t, "ready")
		w.running = one.running
		delete(w.disk, "/farol-folders/a")
		result := withdraw(t, s, one.facts)
		if result.Settled || result.Withdrawn || result.Code != one.code || w.called("withdraw") != 0 {
			t.Error(name, result.Code, w.calls)
		}
	}
	w, s := opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.recorded["withdraw"] = connector.Recorded{
		Status: connector.RecordUnknown,
		Code:   folder.CodeWriteFailed,
	}
	if result := withdraw(t, s, folder.Facts{}); result.Settled || result.Status != connector.RecordUnknown {
		t.Fatal(result.Code)
	}
}

func TestAFolderThatCannotBeMeasuredKeepsItsEvidence(t *testing.T) {
	failure := errors.New("SYNTHETIC_IO")
	for name, fail := range map[string]func(*world){
		"the folder": func(w *world) { w.failing["/farol-folders/a"] = failure },
		"its path":   func(w *world) { w.unreached["/farol-folders/a"] = failure },
	} {
		w, s := opened(t, "ready")
		fail(w)
		w.running = true
		result := withdraw(t, s, folder.Facts{})
		expect(t, connector.Outcome{
			Status: result.Status,
			Code:   result.Code,
		}, connector.RecordDone, "")
		if !result.Settled || result.Vanished != 0 || w.called("withdraw") != 0 || !slices.Equal(result.Unmeasured, []string{folderA}) {
			t.Fatalf("%s: %+v %v", name, result, w.calls)
		}
		// A folder that is gone is withdrawn beside it, and it alone.
		w.running = false
		delete(w.disk, "/farol-folders/c")
		result = withdraw(t, s, folder.Facts{})
		if !result.Settled || result.Vanished != 1 || w.called("withdraw") != 1 || !slices.Equal(result.Unmeasured, []string{folderA}) {
			t.Fatalf("%s: %+v %v", name, result, w.calls)
		}
		state, _ := s.state(context.Background())
		if state.Folder(folderA).AccessCheck == nil || state.Folder(folderC).AccessCheck != nil {
			t.Fatal(name, "the wrong evidence was withdrawn")
		}
	}
}

// A folder on a volume that hangs keeps its check, and the launch check still
// answers. Its one measurement is waited for again, never started again.
func TestAHungFolderIsUnmeasuredWithinTheBoundAndLookedAtOnce(t *testing.T) {
	w, s := opened(t, "ready")
	mounted := make(chan struct{})
	defer close(mounted)
	w.hung = map[string]chan struct{}{"/farol-folders/a": mounted}
	delete(w.disk, "/farol-folders/c")
	var bounds []time.Duration
	s.deps.Deadlines = withdrawTimeout(func(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
		bounds = append(bounds, limit)
		// Every bound, a fortieth of its length.
		return context.WithTimeout(ctx, limit/40)
	})
	for range 2 {
		answered := make(chan *connector.LaunchWithdrawal, 1)
		go func() {
			result := s.Withdraw(context.Background())
			answered <- &result
		}()
		select {
		case result := <-answered:
			if result == nil || !result.Settled || result.Vanished != 1 || !slices.Equal(result.Unmeasured, []string{folderA}) {
				t.Fatalf("%+v", result)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the check waits for the hung folder")
		}
	}
	state, _ := s.state(context.Background())
	if state.Folder(folderA).AccessCheck == nil || state.Folder(folderC).AccessCheck != nil {
		t.Fatal("the wrong evidence was withdrawn")
	}
	if w.looked.Load() != 1 || !slices.Contains(bounds, 20*time.Second) {
		t.Fatal("looked", w.looked.Load(), "within", bounds)
	}
}

// A Quit does not wait for a volume that hangs, and withdraws nothing over it.
func TestAWithdrawalEndsItsLooksWithTheCaller(t *testing.T) {
	w, s := opened(t, "ready")
	mounted := make(chan struct{})
	defer close(mounted)
	w.hung = map[string]chan struct{}{"/farol-folders/a": mounted}
	ctx, leave := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, leave)
	began := time.Now()
	result := s.Withdraw(ctx)
	if took := time.Since(began); took > 10*time.Second || result.Vanished != 0 || !slices.Contains(result.Unmeasured, folderA) || w.called("withdraw") != 0 || w.holding != 0 {
		t.Fatalf("%+v after %s", result, took)
	}
}

// The authority is held from before the facts are asked to the end of the write.
func TestAWithdrawalHoldsTheAuthorityToItsEnd(t *testing.T) {
	w, s := opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	held := func(at string) {
		if w.holding != 1 {
			t.Error(at, "without the authority")
		}
	}
	w.writing = func() { held("written") }
	s.deps.Desktop = desktopFacts(func() folder.Facts { held("asked"); return folder.Facts{} })
	result := s.Withdraw(context.Background())
	if !result.Withdrawn || w.called("withdraw") != 1 || w.holding != 0 {
		t.Fatalf("%+v %v held %d", result, w.calls, w.holding)
	}
	// It is given back where there was nothing to look at too.
	w.doc = nil
	if result := withdraw(t, s, folder.Facts{}); result.Settled || result.Code != folder.CodeUnavailable || w.holding != 0 {
		t.Fatalf("%+v held %d", result, w.holding)
	}
}

func TestNothingIsLookedAtWhileAnotherHoldsTheAuthority(t *testing.T) {
	w, s := opened(t, "ready")
	mounted := make(chan struct{})
	close(mounted)
	w.hung = map[string]chan struct{}{"/farol-folders/a": mounted}
	delete(w.disk, "/farol-folders/a")
	w.taken = true
	s.deps.Desktop = desktopFacts(func() folder.Facts { t.Error("asked"); return folder.Facts{} })
	result := s.Withdraw(context.Background())
	expect(t, connector.Outcome{
		Status: result.Status,
		Code:   result.Code,
	}, connector.RecordRefused, folder.CodeAuthority)
	if result.Settled || result.Withdrawn || result.Drifts != nil || w.looked.Load() != 0 || w.called("withdraw") != 0 {
		t.Fatalf("%+v %v", result, w.calls)
	}
}

// A launch is told all that the withdrawal found, and only what is settled as
// settled.
func TestALaunchIsToldWhatTheWithdrawalFound(t *testing.T) {
	w, s := opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.linked["/farol-folders/c"] = true
	facts := folder.Facts{Closed: true}
	s.deps.Desktop = desktopFacts(func() folder.Facts { return facts })
	for _, want := range []connector.LaunchWithdrawal{
		{Status: connector.RecordRefused, Code: folder.CodeAuthority, Drifts: []folder.Drift{folder.Unmeasured}, Vanished: 2},
		{
			Status:    connector.RecordDone,
			Settled:   true,
			Drifts:    []folder.Drift{folder.Unmeasured},
			Vanished:  2,
			Withdrawn: true,
		},
	} {
		if got := s.Withdraw(context.Background()); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		facts.Closed = false
	}
}

type withdrawTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

func (f withdrawTimeout) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return f(ctx, limit)
}

func (withdrawTimeout) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}
