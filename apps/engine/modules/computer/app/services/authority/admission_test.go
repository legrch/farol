package authority

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	grant "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const (
	rename    = `{"kind":"computer.rename","name":"Another"}`
	strangers = `{"kind":"computer.remove-workspace","workspaceId":"00000000-0000-4000-8000-000000000066"}`
)

func change(t *testing.T, s *Service, w *world, text string) *ChangeResult {
	t.Helper()
	result, err := s.Change(context.Background(), ChangeCommand{Command: command(t, text),
		Apply: func(context.Context) (connector.Recorded, error) {
			return connector.Recorded{Status: connector.RecordDone}, w.reached("apply")
		}})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestASecondChangeIsRefusedWhileTheFirstRuns(t *testing.T) {
	s, w := open(t)
	var second *ChangeResult
	var start *HoldResult
	w.on["apply"] = func() {
		second = change(t, s, w, rename)
		start, _ = s.Hold(context.Background(), HoldCommand{Holder: ConnectorStart})
	}
	if first := change(t, s, w, rename); first.Status != Done || !first.Applied {
		t.Fatal(first.Status, first.Code)
	}
	if second.Status != Refused || second.Code != codeTransition || second.Applied ||
		second.HeldBy != AuthorityChange || second.Running != "computer.rename" {
		t.Fatal("a second change", second.Status, second.Code, second.Held)
	}
	if start.Release != nil {
		t.Fatal("a start beside a change")
	}
	if !slices.Equal(w.asked, []string{"status", "begin", "confirm", "apply"}) {
		t.Fatal(w.asked)
	}
	if after := change(t, s, w, rename); after.Status != Done {
		t.Fatal("the reservation outlived its change", after.Code)
	}
}

// What a connector start did between the first look and the
// reservation is seen under the reservation.
func TestTheFactsAreJudgedAgainUnderTheReservation(t *testing.T) {
	const folder = `{"kind":"computer.update-access","workspaceId":"00000000-0000-4000-8000-000000000001"}`
	for name, row := range map[string]struct {
		holder   Holder
		activate func(*world)
		code     string
	}{
		// A start in progress holds the slot of the connector.
		"connector start": {ConnectorStart, func(w *world) { w.busy, w.running = true, true },
			"CONNECTOR_STOP_REQUIRED"},
	} {
		for _, text := range []string{rename, folder} {
			s, w := open(t)
			w.on["looked"] = func() {
				held, _ := s.Hold(context.Background(), HoldCommand{Holder: row.holder})
				row.activate(w)
				held.Release()
			}
			got := change(t, s, w, text)
			if got.Status != Refused || got.Code != row.code || got.Applied || w.asked != nil {
				t.Error(name, text, got.Status, got.Code, w.asked)
			}
		}
	}
}

// A folder transition that nothing can finish must not hold the folders: with
// the connector stopped a change does not ask for it.
func TestAPendingContinuityDoesNotHoldAStoppedConnectorsFolders(t *testing.T) {
	for _, text := range []string{
		`{"kind":"computer.update-commands"}`,
		`{"kind":"computer.remove-workspace","workspaceId":"00000000-0000-4000-8000-000000000001"}`,
	} {
		s, w := open(t)
		w.continuity = true
		got := change(t, s, w, text)
		if got.Status != Done || !got.Applied || slices.Contains(w.asked, "continuity") {
			t.Error(text, got.Status, got.Code, w.asked)
		}
	}
}

func TestAdmissionAnswers(t *testing.T) {
	for name, row := range map[string]struct {
		command string
		given   func(*world)
		status  Status
		code    string
		asked   []string
	}{
		"unknown command": {`{"kind":"computer.unheard-of"}`, func(*world) {}, Refused, codeInput, nil},
		"running":         {rename, func(w *world) { w.running = true }, Refused, "CONNECTOR_STOP_REQUIRED", nil},
		"starting":        {rename, func(w *world) { w.starting = true }, Refused, "CONNECTOR_STOP_REQUIRED", nil},
		"free": {`{"kind":"general.update"}`, func(w *world) { w.running = true },
			Done, "", []string{"apply"}},
		"unfinished stop": {rename, func(w *world) { w.pending = true }, Refused, codeStopUnfinished, []string{"status"}},
		"unread journal": {rename, func(w *world) { w.failures["status"] = true },
			Unknown, codeUnconfirmed, []string{"status"}},
		"a journal left unwritable over its stop": {rename, func(w *world) { w.pending, w.failures["status"] = true, true },
			Refused, codeStopUnfinished, []string{"status"}},
		"the same after an unconfirmed stop": {`{"kind":"computer.update-commands"}`,
			func(w *world) { w.unconfirmed, w.pending, w.failures["status"] = true, true, true },
			Refused, codeStopUnfinished, []string{"unconfirmed", "status"}},
		// Forgetting the chosen Codex takes a route away: what cannot be read
		// or finished does not hold it, and a running connector still does.
		"a Codex removed over an unread journal": {`{"kind":"host.remove-codex"}`,
			func(w *world) { w.failures["status"] = true }, Done, codeUnconfirmed, []string{"status", "apply"}},
		"a Codex removed over an unfinished stop": {`{"kind":"host.remove-codex"}`,
			func(w *world) { w.pending = true }, Done, codeUnconfirmed, []string{"status", "apply"}},
		"a Codex removed beside a connector": {`{"kind":"host.remove-codex"}`,
			func(w *world) { w.running = true }, Refused, "CONNECTOR_STOP_REQUIRED", nil},
		"another Codex over an unread journal": {`{"kind":"host.select-codex"}`,
			func(w *world) { w.failures["status"] = true }, Unknown, codeUnconfirmed, []string{"status"}},
		"the stop not asked": {rename, func(w *world) { w.failures["idle"] = true },
			Refused, codeTransition, []string{"status"}},
		"stop not begun": {rename, func(w *world) { w.failures["begin"] = true },
			Unknown, codeUnconfirmed, []string{"status", "begin"}},
		"stop not confirmed": {rename, func(w *world) { w.failures["confirm"] = true },
			Unknown, codeUnconfirmed, []string{"status", "begin", "confirm"}},
		"unknown change": {rename, func(w *world) { w.failures["apply"] = true },
			Unknown, codeWrite, []string{"status", "begin", "confirm", "apply"}},
		"unconfirmed stop of a folder change": {`{"kind":"computer.update-commands"}`,
			func(w *world) { w.unconfirmed = true }, Unknown, codeUnconfirmed, []string{"unconfirmed", "status"}},
		"unconfirmed stop that an original stop left": {`{"kind":"computer.update-commands"}`,
			func(w *world) { w.unconfirmed, w.pending = true, true }, Refused, codeStopUnfinished, []string{"unconfirmed", "status"}},
		"unread lifecycle": {`{"kind":"computer.update-commands"}`,
			func(w *world) { w.failures["unconfirmed"] = true }, Unknown, codeUnconfirmed, []string{"unconfirmed", "status"}},
		// Its owner asks Reserve; the command here only applies.
		"key change": {`{"kind":"connector.configure"}`, func(w *world) { w.running = true },
			Done, "", []string{"apply"}},
	} {
		s, w := open(t)
		row.given(w)
		got := change(t, s, w, row.command)
		if got.Status != row.status || got.Code != row.code || !slices.Equal(w.asked, row.asked) {
			t.Error(name, got.Status, got.Code, w.asked)
		}
		if free, _ := s.Hold(context.Background(), HoldCommand{Holder: ConnectorStart}); free.Release == nil || w.claimed {
			t.Error(name, "keeps the authority")
		}
	}
}

func TestAChangeWithoutACommandOrItsFunctionIsInvalid(t *testing.T) {
	s, w := open(t)
	for _, given := range []ChangeCommand{{}, {Command: command(t, rename)}} {
		result, err := s.Change(context.Background(), given)
		if err != nil || result.Status != Refused || result.Code != codeInput || w.asked != nil {
			t.Fatal(result, err, w.asked)
		}
	}
}

func TestAChangeThatAnswersNoStatusIsUnknown(t *testing.T) {
	s, _ := open(t)
	got, err := s.Change(context.Background(), ChangeCommand{Command: command(t, rename),
		Apply: func(context.Context) (connector.Recorded, error) { return connector.Recorded{}, nil }})
	if err != nil || got.Status != Unknown || got.Code != codeWrite || !got.Applied {
		t.Fatal(got, err)
	}
}

func TestAnAdmittedChangeOutlivesItsCaller(t *testing.T) {
	s, w := open(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := s.Change(ctx, ChangeCommand{Command: command(t, rename),
		Apply: func(ctx context.Context) (connector.Recorded, error) {
			if ctx.Err() != nil {
				t.Error("the change was abandoned")
			}
			return connector.Recorded{Status: connector.RecordDone}, w.reached("apply")
		}})
	if err != nil || result.Status != Done {
		t.Fatal(result, err)
	}
}

func TestTheKeyChangeHoldsTheAuthorityAndTheSlot(t *testing.T) {
	s, w := open(t)
	ctx := context.Background()
	reserved, err := s.Reserve(ctx, ReserveCommand{})
	if err != nil || reserved.Status != Done || reserved.Release == nil || !w.claimed {
		t.Fatal(reserved, err)
	}
	if other := change(t, s, w, rename); other.Status != Refused || other.Code != codeTransition || other.HeldBy != AuthorityChange {
		t.Fatal("a change beside the key change", other.Status, other.Code)
	}
	if again, _ := s.Reserve(ctx, ReserveCommand{}); again.Release != nil || again.Code != codeTransition {
		t.Fatal("two key changes", again.Code)
	}
	reserved.Release()
	if w.claimed {
		t.Fatal("the slot is kept")
	}
	// Also where the journal can no longer be read.
	for _, unread := range []bool{false, true} {
		w.pending, w.failures["status"] = true, unread
		if refused, _ := s.Reserve(ctx, ReserveCommand{}); refused.Release != nil || refused.Code != codeStopUnfinished || w.claimed {
			t.Fatal("over an unfinished stop", refused.Code)
		}
	}
	w.pending = false
	if refused, _ := s.Reserve(ctx, ReserveCommand{}); refused.Release != nil || refused.Code != codeTransition || w.claimed {
		t.Fatal("over a journal that cannot be read", refused.Code)
	}
	w.failures["status"] = false
	w.busy = true
	if refused, _ := s.Reserve(ctx, ReserveCommand{}); refused.Release != nil || refused.Code != codeRunning {
		t.Fatal("beside a connector task", refused.Code)
	}
	w.busy = false
	if free, _ := s.Reserve(ctx, ReserveCommand{}); free.Release == nil {
		t.Fatal("a refused key change kept the authority", free.Code)
	}
}

// A publication and a start of the connector exclude each other whichever comes
// first, and none is made over a connector that runs.
func TestAPublicationIsRefusedWhileAConnectorStartsOrRuns(t *testing.T) {
	ctx := context.Background()
	publication := func(s *Service) *ReservePublicationResult {
		result, err := s.ReservePublication(ctx, ReservePublicationCommand{})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	for name, row := range map[string]struct {
		given func(*world, *Service)
		code  string
	}{
		"running":  {func(w *world, _ *Service) { w.running = true }, "CONNECTOR_STOP_REQUIRED"},
		"starting": {func(w *world, _ *Service) { w.starting = true }, "CONNECTOR_STOP_REQUIRED"},
		"a start that holds the authority": {func(_ *world, s *Service) {
			_, _ = s.Hold(ctx, HoldCommand{Holder: ConnectorStart})
		}, "CONNECTOR_STOP_REQUIRED"},
		// The owner's Connect starts under the hold of its key change.
		"a start under a key change": {func(w *world, s *Service) {
			_, _ = s.Reserve(ctx, ReserveCommand{})
			w.starting = true
		}, "CONNECTOR_STOP_REQUIRED"},
		"a key change": {func(_ *world, s *Service) { _, _ = s.Reserve(ctx, ReserveCommand{}) }, codeTransition},
		"another change": {func(_ *world, s *Service) {
			_, _ = s.Hold(ctx, HoldCommand{Holder: AuthorityChange})
		}, codeTransition},
	} {
		s, w := open(t)
		row.given(w, s)
		before := s.taken()
		if got := publication(s); got.Status != Refused || got.Code != row.code || got.Release != nil || s.taken() != before {
			t.Error(name, got.Status, got.Code, s.taken())
		}
	}

	// A new host publishes before the desktop said what it knows, and beside a
	// check, which holds the slot alone.
	s, w := open(t)
	w.closed, w.checking = true, true
	got := publication(s)
	if got.Status != Done || got.Release == nil {
		t.Fatal(got.Status, got.Code)
	}
	if start, _ := s.Hold(ctx, HoldCommand{Holder: ConnectorStart}); start.Release != nil {
		t.Fatal("a start beside a publication")
	}
	got.Release()
	if start, _ := s.Hold(ctx, HoldCommand{Holder: ConnectorStart}); start.Release == nil {
		t.Fatal("the publication kept the authority")
	}
}

// A desktop that quits, or that an installed update holds, admits no new work of
// the authority, whichever of the two looks finds it closed. A change that was
// admitted before runs to its end, and an update called off opens it again.
func TestAClosedDesktopAdmitsNoNewAuthorityWork(t *testing.T) {
	ctx := context.Background()
	for look := 1; look <= 2; look++ {
		s, w := open(t)
		asked := 0
		w.on["desktop asked"] = func() { asked++; w.closed = asked >= look }
		if got := change(t, s, w, rename); got.Status != Refused || got.Code != codeTransition || got.Applied || len(w.asked) != 0 {
			t.Fatal("a change at look", look, got.Status, got.Code, w.asked)
		}
		if s.taken() || w.claimed {
			t.Fatal("a refused change kept the authority or the slot at look", look)
		}
	}
	// A desktop that has told nothing answers closed, and that alone refuses
	// each command that changes the authority, whatever else is asked of it.
	for _, kind := range []string{
		"host.configure-codex-tasks", "host.clear-codex-tasks", "computer.rename", "computer.add-workspace",
		"computer.remove-workspace", "computer.update-exclusions", "computer.update-access",
		"computer.update-git-history", "computer.update-commands", "computer.update-file-policy",
		"computer.verify-workspace",
	} {
		s, w := open(t)
		w.closed = true
		if got := change(t, s, w, `{"kind":"`+kind+`"}`); got.Status != Refused || got.Code != codeTransition || got.Applied || w.asked != nil {
			t.Error(kind, got.Status, got.Code, w.asked)
		}
		if got, err := s.Admit(ctx, AdmitQuery{Kind: admission.Command(kind)}); err != nil || got.Code != codeTransition {
			t.Error(kind, got, err)
		}
	}
	s, w := open(t)
	w.closed, w.checking = true, true
	if got := change(t, s, w, `{"kind":"computer.remove-workspace","workspaceId":"00000000-0000-4000-8000-000000000001"}`); got.Code != codeTransition || !w.checking {
		t.Fatal("a refused revocation ended a check", got.Code)
	}
	w.checking = false
	if refused, _ := s.Reserve(ctx, ReserveCommand{}); refused.Release != nil || refused.Status != Refused || refused.Code != codeTransition || w.claimed || s.taken() {
		t.Fatal("a key change", refused.Code)
	}
	w.closed = false
	reserved, _ := s.Reserve(ctx, ReserveCommand{})
	if reserved.Release == nil {
		t.Fatal("an update that was called off still refuses", reserved.Code)
	}
	reserved.Release()
	got, err := s.Change(ctx, ChangeCommand{Command: command(t, rename), Apply: func(context.Context) (connector.Recorded, error) {
		w.closed = true
		return connector.Recorded{Status: Done}, nil
	}})
	if err != nil || got.Status != Done {
		t.Fatal("a change under way did not finish", got.Status, got.Code, err)
	}
}

// Nothing that claims the slot runs beside the Stop of an idle connector and
// the change after it. Only the verification of a folder, which claims the slot
// itself, finds it free.
func TestAChangeOverAnIdleConnectorHoldsTheSlot(t *testing.T) {
	for text, alone := range map[string]bool{
		rename:                              true,
		`{"kind":"computer.add-workspace"}`: true,
		`{"kind":"computer.verify-workspace","workspaceId":"00000000-0000-4000-8000-000000000001"}`: false,
	} {
		s, w := open(t)
		for _, point := range []string{"begin", "apply"} {
			w.on[point] = func() {
				if w.claimed != alone {
					t.Error(text, point, "claimed", w.claimed)
				}
			}
		}
		if got := change(t, s, w, text); got.Status != Done || !got.Applied || w.claimed {
			t.Error(text, got.Status, got.Code, w.claimed)
		}
	}
	// Taken between the last look and the claim: nothing was asked to stop.
	s, w := open(t)
	w.on["status"] = func() { w.busy = true }
	if got := change(t, s, w, rename); got.Status != Refused || got.Code != "CONNECTOR_STOP_REQUIRED" || got.Applied ||
		!slices.Equal(w.asked, []string{"status"}) {
		t.Error("a taken slot", got.Status, got.Code, w.asked)
	}
}

// A panic of a port leaves neither the authority nor the slot held, on the way
// to the reservation, at its release, and where the release of the slot panics.
func TestAPanicFreesTheReservation(t *testing.T) {
	panics := func(run func()) {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		run()
	}
	for _, point := range []string{"status", "freed"} {
		s, w := open(t)
		w.on[point] = func() { panic(point) }
		panics(func() {
			reserved, _ := s.Reserve(context.Background(), ReserveCommand{})
			reserved.Release()
		})
		if held, _ := s.Hold(context.Background(), HoldCommand{Holder: ConnectorStart}); held.Release == nil {
			t.Error(point, "the authority is kept")
		}
		if point == "status" && w.claimed {
			t.Error(point, "the slot is kept")
		}
	}
}

// An abandoned check does not lock the owner out of taking a folder or the
// writing in one away. Everything else waits for it.
func TestARevocationEndsTheHoldOfACheck(t *testing.T) {
	const folder = `"workspaceId":"00000000-0000-4000-8000-000000000001"`
	remove, narrow := `{"kind":"computer.remove-workspace",`+folder+`}`, `{"kind":"computer.update-access",`+folder+`,"access":"read"}`
	for _, text := range []string{remove, narrow} {
		for _, running := range []bool{false, true} {
			s, w := open(t)
			w.checking, w.running = true, running
			if got := change(t, s, w, text); got.Status != Done || !got.Applied || w.checking || got.ConnectorStopped != running {
				t.Error(text, running, got.Status, got.Code, w.checking)
			}
		}
	}
	for name, row := range map[string]struct {
		text  string
		given func(*world, *Service)
		code  string
	}{
		"more access": {`{"kind":"computer.update-access",` + folder + `,"access":"write"}`, nil, "CONNECTOR_STOP_REQUIRED"},
		"a rename":    {rename, nil, "CONNECTOR_STOP_REQUIRED"},
		"a holder": {remove, func(_ *world, s *Service) {
			_, _ = s.Hold(context.Background(), HoldCommand{Holder: AuthorityChange})
		}, codeTransition},
	} {
		s, w := open(t)
		w.checking = true
		if row.given != nil {
			row.given(w, s)
		}
		if got := change(t, s, w, row.text); got.Status != Refused || got.Code != row.code || !w.checking || w.asked != nil {
			t.Error(name, got.Status, got.Code, w.checking, w.asked)
		}
	}
}

const (
	removal  = `{"kind":"computer.remove-workspace","workspaceId":"00000000-0000-4000-8000-000000000001"}`
	readOnly = `{"kind":"computer.update-access","workspaceId":"00000000-0000-4000-8000-000000000001","access":"read"}`
	noShell  = `{"kind":"computer.update-commands","commands":"none"}`
	writable = `{"kind":"computer.update-access","workspaceId":"00000000-0000-4000-8000-000000000001","access":"write"}`
	shell    = `{"kind":"computer.update-commands","commands":"workspace"}`
)

// published writes the change a command asks for over the world's settings as
// their owner would: through the publication, told what the authority told it.
func published(w *world, text string) func(context.Context) (connector.Recorded, error) {
	const folder = "00000000-0000-4000-8000-000000000001"
	rules := map[string]func(settings.State) (settings.Delta, error){
		removal:  func(s settings.State) (settings.Delta, error) { return settings.Remove(s, folder) },
		readOnly: func(s settings.State) (settings.Delta, error) { return settings.SetAccess(s, folder, grant.ReadAccess) },
		noShell:  func(s settings.State) (settings.Delta, error) { return settings.SetCommands(s, grant.NoCommands) },
		writable: func(s settings.State) (settings.Delta, error) {
			return settings.SetAccess(s, folder, grant.WriteAccess)
		},
		shell: func(s settings.State) (settings.Delta, error) {
			return settings.SetCommands(s, grant.WorkspaceCommands)
		},
	}
	return func(ctx context.Context) (connector.Recorded, error) {
		next, err := settings.Publication(w.saved, settings.Ruled(rules[text]),
			settings.Write{Unstopped: ctx.Value(capability.NothingStopped{}) != nil})
		if err != nil {
			return connector.Recorded{Status: connector.RecordRefused, Code: err.Error()}, nil
		}
		w.saved = next
		return connector.Recorded{Status: connector.RecordDone, Document: next}, nil
	}
}

// granted gives the saved folder the right to write and the owner its commands,
// so that each reduction takes something away.
func granted(w *world) {
	held, _ := w.saved.List("computer.workspaces")[0].(*document.Object)
	w.saved = w.saved.With("computer.workspaces", []any{held.With("access", "write")}).With("computer.commands", "workspace")
}

func apply(t *testing.T, s *Service, w *world, text string) *ChangeResult {
	t.Helper()
	result, err := s.Change(context.Background(), ChangeCommand{Command: command(t, text), Apply: published(w, text)})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// The settings owner withdraws the approval before it writes, so taking access
// away waits for no stop that cannot be had. Giving access does.
func TestTakingAccessAwayWaitsForNoStop(t *testing.T) {
	reductions := []string{removal, readOnly, noShell}
	unconfirmed := []any{Unknown, codeUnconfirmed}
	refused := []any{Refused, codeTransition}
	for name, row := range map[string]struct {
		given func(*world)
		// extends is what a change which gives access is answered.
		extends []any
	}{
		"an unconfirmed Stop":           {func(w *world) { w.unconfirmed = true }, unconfirmed},
		"a journal that cannot be read": {func(w *world) { w.failures["status"] = true }, unconfirmed},
		"a journal left unwritable over its stop": {func(w *world) { w.pending, w.failures["status"] = true, true },
			[]any{Refused, codeStopUnfinished}},
		"an idle Stop that is not asked": {func(w *world) { w.failures["idle"] = true }, refused},
		"an unconfirmed Stop over a connector": {func(w *world) {
			w.unconfirmed, w.running, w.failures["halt"] = true, true, true
		}, unconfirmed},
		"a Stop marker that cannot be read": {func(w *world) { w.failures["unconfirmed"] = true }, unconfirmed},
		"an original stop that restricts":   {func(w *world) { w.pending = true }, []any{Refused, codeStopUnfinished}},
		"an effect without an end":          {func(w *world) { w.unresolved, w.running = true, true }, refused},
		"a runtime of unknown outcome": {func(w *world) {
			w.saved = w.saved.With("connectors.secureMcp.runtime.state", "outcome_unknown").
				With("connectors.secureMcp.attachment", nil)
		}, []any{Refused, settings.ConnectorUnknown.Error()}},
		"a connector write of unknown outcome": {func(w *world) {
			w.saved, w.running = w.saved.With("setup.connect.outcomeUnknown", true), true
		}, refused},
	} {
		for _, text := range reductions {
			s, w := open(t)
			row.given(w)
			if text != removal {
				granted(w)
			}
			got := apply(t, s, w, text)
			// The success names the stop that nothing confirmed, where the halt
			// did not confirm one.
			if got.Status != Done || got.Code != codeUnconfirmed && !(got.Code == "" && got.ConnectorStopped) ||
				!got.Applied || w.claimed ||
				slices.Contains(w.asked, "admit") || slices.Contains(w.asked, "begin") {
				t.Error(name, text, got.Status, got.Code, w.asked)
			}
		}
		for _, text := range []string{writable, shell} {
			s, w := open(t)
			row.given(w)
			if got := apply(t, s, w, text); got.Status != row.extends[0] || got.Code != row.extends[1] {
				t.Error(name, "extends", text, got.Status, got.Code, w.asked)
			}
		}
	}
}

// A connector that runs is stopped by the ordinary halt, with no original stop
// which would be left to finish. The change is made either way, and where
// nothing confirmed the stop the connection stays on record as of unknown
// outcome.
func TestAReductionKeepsOnRecordWhatNothingStopped(t *testing.T) {
	for name, row := range map[string]struct {
		given         func(*world)
		stopped, kept bool
	}{
		"stopped":            {func(w *world) { w.running = true }, true, false},
		"its stop fails":     {func(w *world) { w.running, w.failures["halt"] = true, true }, false, true},
		"then stopped":       {func(w *world) { w.running, w.unconfirmed = true, true }, true, false},
		"an effect outlives": {func(w *world) { w.running, w.unresolved = true, true }, true, true},
		"an unconfirmed Stop with nothing running": {func(w *world) { w.unconfirmed = true }, false, true},
		"an original stop that restricts":          {func(w *world) { w.pending = true }, false, true},
		"an idle Stop that fails":                  {func(w *world) { w.failures["confirm"] = true }, false, true},
		"an idle Stop":                             {func(*world) {}, false, false},
	} {
		for _, text := range []string{removal, readOnly, noShell} {
			s, w := open(t)
			row.given(w)
			granted(w)
			got := apply(t, s, w, text)
			runtime := w.saved.Get("connectors.secureMcp.runtime")
			if code := map[bool]string{true: codeUnconfirmed}[row.kept]; got.Code != code {
				t.Error(name, text, got.Code, "want", code)
			}
			if got.Status != Done || got.ConnectorStopped != row.stopped || got.SettingsStopped ||
				(w.saved.Text("connectors.secureMcp.runtime.state") == "outcome_unknown") != row.kept ||
				!row.kept && runtime != nil || slices.Contains(w.asked, "admit") ||
				slices.Contains(w.asked, "clear") != row.stopped {
				t.Error(name, text, got.Status, got.Code, got.ConnectorStopped, runtime, w.asked)
			}
		}
	}
}

// What the settings owner says of its success is kept, except where a connector
// that ran was not confirmed stopped: that is what the owner is told then.
func TestAReductionNamesAStopThatFailedOverAWritersName(t *testing.T) {
	const held = "SETTINGS_SAVED_ACCESS_HELD"
	for name, row := range map[string]struct {
		given func(*world)
		code  string
	}{
		"nothing ran":          {func(w *world) { w.unconfirmed = true }, held},
		"stopped":              {func(w *world) { w.running = true }, held},
		"a stop not confirmed": {func(w *world) { w.running, w.failures["halt"] = true, true }, codeUnconfirmed},
	} {
		s, w := open(t)
		row.given(w)
		result, err := s.Change(context.Background(), ChangeCommand{Command: command(t, removal),
			Apply: func(context.Context) (connector.Recorded, error) {
				return connector.Recorded{Status: connector.RecordDone, Code: held}, nil
			}})
		if err != nil || result.Status != Done || result.Code != row.code {
			t.Error(name, result, err)
		}
	}
}

// A change is announced before anything is stopped or withdrawn for it, and
// taken back only where it is then refused. One of which that is not known stays,
// and one that is refused before anything is asked is announced to nobody.
func TestAChangeIsAnnouncedBeforeAnythingIsStopped(t *testing.T) {
	for name, row := range map[string]struct {
		text  string
		given func(*world)
		order []string
	}{
		"a reduction over a connector": {removal, func(w *world) { w.running = true },
			[]string{"unconfirmed", "status", "announce", "halt", "apply", "clear"}},
		"a reduction":            {removal, func(*world) {}, []string{"unconfirmed", "status", "announce", "begin", "confirm", "apply"}},
		"a drain":                {folders, func(w *world) { w.running = true }, slices.Insert(slices.Clone(order), 1, "announce")},
		"a drain that ends":      {folders, func(w *world) { w.running, w.failures["halt"] = true, true }, append(slices.Insert(slices.Clone(order[:8]), 1, "announce"), "current", "unknown")},
		"an idle Stop fails":     {folders, func(w *world) { w.failures["begin"] = true }, []string{"unconfirmed", "status", "announce", "begin", "unknown"}},
		"an idle Stop not asked": {folders, func(w *world) { w.failures["idle"] = true }, []string{"unconfirmed", "status", "announce", "retract"}},
		"a folder not saved":     {strangers, func(w *world) { w.running = true }, []string{"unconfirmed", "status"}},
	} {
		s, w := open(t)
		row.given(w)
		if _, err := s.Change(context.Background(), ChangeCommand{Command: command(t, row.text),
			Apply: func(context.Context) (connector.Recorded, error) {
				return connector.Recorded{Status: connector.RecordDone}, w.reached("apply")
			},
			Announce: func(context.Context) func(bool) string {
				_ = w.reached("announce")
				return func(refused bool) string {
					_ = w.reached(map[bool]string{true: "retract", false: "unknown"}[refused])
					return ""
				}
			}}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(w.asked, row.order) {
			t.Error(name, w.asked)
		}
	}
}

// Where the owner of the settings alone holds what was taken away, the unknown
// answer says so in place of the Stop's own code. It stays unknown, and neither a
// refusal nor a change that was made says it.
func TestAnUnmadeChangeSaysWhatARestartMayGiveBack(t *testing.T) {
	const here = "HELD_HERE"
	for name, row := range map[string]struct {
		given  func(*world)
		held   string
		status Status
		code   string
	}{
		"a drain that ends":         {func(w *world) { w.running, w.failures["halt"] = true, true }, here, Unknown, here},
		"a drain that ends, marked": {func(w *world) { w.running, w.failures["halt"] = true, true }, "", Unknown, codeUnconfirmed},
		"an idle Stop fails":        {func(w *world) { w.failures["begin"] = true }, here, Unknown, here},
		"an idle Stop not asked":    {func(w *world) { w.failures["idle"] = true }, here, Refused, codeTransition},
		"made":                      {func(*world) {}, here, Done, ""},
	} {
		s, w := open(t)
		row.given(w)
		got, err := s.Change(context.Background(), ChangeCommand{Command: command(t, folders),
			Apply: func(context.Context) (connector.Recorded, error) {
				return connector.Recorded{Status: connector.RecordDone}, nil
			},
			Announce: func(context.Context) func(bool) string { return func(bool) string { return row.held } }})
		if err != nil || got.Status != row.status || got.Code != row.code {
			t.Error(name, got.Status, got.Code, err)
		}
	}
}

// The mark of the change hangs until its limit, and then the Stop ends unknown.
// The answer comes after that one limit, stays unknown, says what a restart may
// give back and shows a change that was not made. The next change is admitted.
func TestAHangingAnnouncementBeforeAnUnknownStopIsAnswered(t *testing.T) {
	const here, limit = "HELD_HERE", 2 * time.Second
	for name, given := range map[string]func(*world){
		"a drain":      func(w *world) { w.running, w.failures["halt"] = true, true },
		"an idle Stop": func(w *world) { w.failures["begin"] = true },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, w := open(t)
				given(w)
				began := time.Now()
				got, err := s.Change(context.Background(), ChangeCommand{Command: command(t, folders),
					Apply: func(context.Context) (connector.Recorded, error) {
						t.Error("the change was made")
						return connector.Recorded{Status: connector.RecordDone}, nil
					},
					Announce: func(context.Context) func(bool) string {
						time.Sleep(limit)
						return func(refused bool) string {
							if refused {
								t.Error("an unknown Stop is no refusal")
							}
							return here
						}
					}})
				if err != nil || got.Status != Unknown || got.Code != here || got.Applied {
					t.Fatal(got.Status, got.Code, got.Applied, err)
				}
				if waited := time.Since(began); waited != limit {
					t.Fatal(waited)
				}
				w.running, w.failures = false, map[string]bool{}
				if next := change(t, s, w, rename); next.Status != Done {
					t.Fatal(next.Status, next.Code)
				}
			})
		})
	}
}

// Admit answers what Change would first answer, and does nothing.
func TestAdmitOnlyLooks(t *testing.T) {
	const route = "host.configure-codex-tasks"
	for name, row := range map[string]struct {
		kind  string
		given func(*world)
		code  string
	}{
		"free":            {route, func(*world) {}, ""},
		"unknown command": {"host.unheard-of", func(*world) {}, codeInput},
		"closed":          {route, func(w *world) { w.closed = true }, codeTransition},
		"running":         {route, func(w *world) { w.running = true }, "CONNECTOR_STOP_REQUIRED"},
	} {
		s, w := open(t)
		row.given(w)
		got, err := s.Admit(context.Background(), AdmitQuery{Kind: admission.Command(row.kind)})
		if err != nil || got.Code != row.code || w.asked != nil || s.taken() {
			t.Error(name, got, err, w.asked)
		}
	}
	s, w := open(t)
	var during, free *AdmitResult
	w.on["apply"] = func() {
		during, _ = s.Admit(context.Background(), AdmitQuery{Kind: route})
		free, _ = s.Admit(context.Background(), AdmitQuery{Kind: "general.update"})
	}
	if change(t, s, w, rename); during.Code != codeTransition || free.Code != "" {
		t.Error("beside a change: ", during, free)
	}
	s.deps.Records = nil
	if got, _ := s.Admit(context.Background(), AdmitQuery{Kind: route}); got.Code != codeUnavailable {
		t.Error("without settings: ", got)
	}
}
