package authority

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const folders = `{"kind":"computer.update-commands","commands":"verification"}`

// The one order of a drain, from the admission of the stop to the change, with
// every place where it asks whether it is still current.
var order = []string{
	"unconfirmed", "continuity", "current", "current", "unconfirmed", "current", "admit",
	"halt", "stop_ack", "current", "current",
	"current", "current", "settings_intent", "current", "current", "write", "current", "settings_ack",
	"current", "cleanup_intent", "cleanup_ack", "prerequisite_complete", "current",
	"current", "apply", "current",
}

func drainable(t *testing.T) (*Capability, *world) {
	s, w := open(t)
	w.running = true
	return s, w
}

func TestADrainKeepsItsOrder(t *testing.T) {
	s, w := drainable(t)
	before := w.saved
	got := change(t, s, w, folders)
	if got.Status != Done || !got.Applied || !slices.Equal(w.asked, order) {
		t.Fatal(got.Status, got.Code, w.asked)
	}
	request := w.stopped
	if request.OperationID != "id-1" || request.StopEffectID != "id-2" || request.SettingsEffectID != "id-3" ||
		request.CleanupEffectID != "id-4" || request.Purpose != "workspace-change" ||
		request.SettingsDigest != settings.DocumentDigest(before) || request.ConsentDigest != settings.ConsentDigest(before) {
		t.Fatal(request)
	}
	if w.claimed {
		t.Fatal("the slot is kept")
	}
}

// A step that fails ends the drain there: the change is not applied, no later
// step runs and the answer is unknown once the stop was admitted.
func TestNoStepFollowsAFailedOne(t *testing.T) {
	for at, step := range order {
		if at < slices.Index(order, "admit") || step == "current" || step == "apply" {
			continue
		}
		s, w := drainable(t)
		w.failures[step] = true
		got := change(t, s, w, folders)
		code := codeUnconfirmed
		if at >= slices.Index(order, "settings_intent") {
			code = codeWrite
		}
		if got.Status != Unknown || got.Code != code || got.Applied {
			t.Error(step, got.Status, got.Code, got.Applied)
		}
		if got.ConnectorStopped != (at >= slices.Index(order, "stop_ack")) ||
			got.SettingsStopped != (at >= slices.Index(order, "settings_ack")) {
			t.Error(step, "says", got.ConnectorStopped, got.SettingsStopped)
		}
		want := slices.Clone(order[:at+1])
		// It is asked once more after the phase that failed.
		if !slices.Equal(w.asked, append(want, "current")) {
			t.Error(step, w.asked)
		}
	}
}

// A connector that answers that it did not close is not stopped, whatever else
// its answer names.
func TestACloseThatDidNotCloseStopsNothing(t *testing.T) {
	s, w := drainable(t)
	w.open = true
	got := change(t, s, w, folders)
	if got.Status != Unknown || got.Code != codeUnconfirmed || got.Applied || got.ConnectorStopped ||
		slices.Contains(w.asked, "stop_ack") {
		t.Fatal(got.Status, got.Code, w.asked)
	}
}

func TestADrainThatIsNoLongerCurrentIsNotApplied(t *testing.T) {
	withdrawals := map[string]func(*world){
		"quit":              func(w *world) { w.closed = true },
		"unresolved effect": func(w *world) { w.unresolved = true },
		"another write":     func(w *world) { w.saved = w.saved.With("revision", w.saved.Count("revision")+1) },
		"another computer": func(w *world) {
			w.saved = w.saved.With("computer.generation", w.saved.Count("computer.generation")+1)
		},
		"another consent": func(w *world) {
			folder, _ := w.saved.List("computer.workspaces")[0].(*document.Object)
			w.saved = w.saved.With("computer.workspaces", []any{folder.With("access", "write")})
		},
	}
	// Before the change and after every step that leaves one to take.
	for _, point := range []string{"continuity", "stop_ack", "settings_ack", "prerequisite_complete"} {
		for name, withdraw := range withdrawals {
			// The stopped write itself moves the revision.
			if name == "another write" && point == "stop_ack" {
				continue
			}
			s, w := drainable(t)
			w.on[point] = func() { withdraw(w) }
			got := change(t, s, w, folders)
			status := Unknown
			if point == "continuity" {
				status = Refused
			}
			// Over these documents the revision and the consent are asked of the
			// document the drain was admitted over.
			if point == "continuity" && (name == "another write" || name == "another computer" || name == "another consent") {
				continue
			}
			if got.Applied || got.Status != status || slices.Contains(w.asked, "apply") {
				t.Error(point, name, got.Status, got.Code, strings.Join(w.asked, " "))
			}
		}
	}
}

func TestADrainIsRefusedBeforeAnythingIsAdmitted(t *testing.T) {
	for name, given := range map[string]func(*world){
		"settings that cannot be read": func(w *world) { w.saved = nil },
		"a record that cannot be read": func(w *world) { w.failures["continuity"] = true },
	} {
		s, w := drainable(t)
		given(w)
		if got := change(t, s, w, folders); got.Status != Refused || got.Code != codeUnavailable || slices.Contains(w.asked, "admit") || w.claimed {
			t.Error(name, got.Status, got.Code, w.asked)
		}
		// Only settings that show nothing may hide what was to be taken away.
		if (w.missed == 1) != (w.saved == nil) {
			t.Error(name, "told to the owner of the settings", w.missed)
		}
	}
	for name, given := range map[string]func(*world){
		"busy":       func(w *world) { w.on["unconfirmed"] = func() { w.busy = true } },
		"starting":   func(w *world) { w.on["unconfirmed"] = func() { w.starting = true } },
		"unclaimed":  func(w *world) { w.failures["claim"] = true },
		"continuity": func(w *world) { w.continuity = true },
		"no binding": func(w *world) { w.failures["binding"] = true },
		"generation": func(w *world) { w.generation = "2" },
		"gone":       func(w *world) { w.on["continuity"] = func() { w.running = false } },
	} {
		s, w := drainable(t)
		given(w)
		got := change(t, s, w, folders)
		if got.Status != Refused || got.Code != codeTransition || slices.Contains(w.asked, "admit") || w.claimed {
			t.Error(name, got.Status, got.Code, w.asked)
		}
	}
	s, w := drainable(t)
	got := change(t, s, w, `{"kind":"computer.remove-workspace","workspaceId":"00000000-0000-4000-8000-000000000066"}`)
	if got.Status != Refused || got.Code != codeTransition || slices.Contains(w.asked, "admit") {
		t.Error("a folder that is not saved", got.Status, got.Code, w.asked)
	}
}

// The answer of the change is not the answer of the whole operation: a drain
// that stopped the connector says so also where the change was then refused.
func TestARefusedChangeAfterADrainSaysWhatWasStopped(t *testing.T) {
	s, w := drainable(t)
	got, err := (Writer{
		Authority: s,
		Apply: func(context.Context) (connector.Recorded, error) {
			return connector.Recorded{
				Status: connector.RecordRefused,
				Code:   "WORKSPACE_NOT_FOUND",
			}, w.reached("apply")
		},
	}).Change(context.Background(), ChangeCommand{Command: command(t, folders)})
	if err != nil || got.Status != Refused || got.Code != "WORKSPACE_NOT_FOUND" || !got.Applied ||
		!got.ConnectorStopped || !got.SettingsStopped {
		t.Fatal(got, err)
	}
}

type held struct {
	state   journal.Custody
	readErr error
}

func (h held) TransitionStatus(context.Context) (journal.Custody, error) { return h.state, h.readErr }

func TestARecordedFolderChangeIsPending(t *testing.T) {
	entry := func(id string, phase journal.Phase) journal.Entry {
		return journal.Entry{
			Request: journal.Request{OperationID: id},
			Phase:   phase,
		}
	}
	discharged := entry("a", journal.Intent)
	discharged.DischargedBy = "b"
	custody := func(restricted, present bool, delivery string, entries ...journal.Entry) held {
		return held{state: journal.Custody{
			Present:    present,
			Restricted: restricted,
			Delivery:   delivery,
			Journal:    journal.Journal{Entries: entries},
		}}
	}
	unreadable := errors.New("unreadable")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, row := range map[string]struct {
		ctx     context.Context
		custody held
		pending bool
		failed  error
	}{
		"none":       {custody: custody(false, true, "not_recorded")},
		"absent":     {custody: custody(false, false, "not_recorded")},
		"restricted": {custody: custody(true, true, "not_recorded"), pending: true},
		"recorded":   {custody: custody(false, true, "not_recorded", entry("a", journal.Intent)), pending: true},
		"committed":  {custody: custody(false, true, "not_recorded", entry("a", journal.Committed))},
		"settled":    {custody: custody(false, true, "not_recorded", discharged, entry("b", journal.Refused))},
		"one of many": {
			custody: custody(false, true, "not_recorded", discharged, entry("b", journal.Refused), entry("c", journal.WithdrawIntent)),
			pending: true,
		},
		"two recorded": {
			custody: custody(true, true, "not_recorded", entry("a", journal.Intent), entry("b", journal.Prepared)),
			pending: true,
			failed:  errContinuity,
		},
		"delivery claim": {custody: custody(false, true, "recorded"), pending: true, failed: errContinuity},
		"unreadable":     {custody: held{readErr: unreadable}, pending: true, failed: unreadable},
		"ended context":  {ctx: ended, custody: custody(false, true, "not_recorded"), pending: true, failed: errContinuity},
	} {
		ctx := row.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		pending, err := pendingContinuity(ctx, row.custody)
		if pending != row.pending || err != row.failed {
			t.Error(name, pending, err)
		}
	}
}

func TestNoCustodyOrContextIsPending(t *testing.T) {
	for name, call := range map[string]func() (bool, error){
		"no custody": func() (bool, error) { return pendingContinuity(context.Background(), nil) },
		"no context": func() (bool, error) { return pendingContinuity(nil, held{}) },
	} {
		if pending, err := call(); !pending || err != errContinuity {
			t.Error(name, pending, err)
		}
	}
}
