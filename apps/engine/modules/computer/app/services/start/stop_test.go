package start

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// wholeStop is the ordinary Stop: the journal is read before anything is
// withdrawn and again under the turn.
var wholeStop = []string{"original-stop", "original-stop", "closing", "begin-stop", "wait-stop", "tunnel-stop",
	"close-session", "confirm-stop"}

func stop(t *testing.T, s *Service, ctx context.Context, command StopCommand) Outcome {
	t.Helper()
	result, err := s.Stop(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	return result.Outcome
}

func stopAside(t *testing.T, s *Service, ctx context.Context, command StopCommand) <-chan Outcome {
	t.Helper()
	done := make(chan Outcome, 1)
	go func() { done <- stop(t, s, ctx, command) }()
	return done
}

func connected(t *testing.T) (*world, *Service) {
	t.Helper()
	w, s := newWorld(t, "ready")
	w.running = true
	return w, s
}

// count is how often one call was made.
func (w *world) count(event string) (n int) {
	for _, call := range w.calls() {
		if call == event {
			n++
		}
	}
	return n
}

func unconfirmedStop(t *testing.T, name string, outcome Outcome) {
	t.Helper()
	if outcome.Status != Unknown || outcome.Code != string(connector.RefusedStopUnconfirmed) {
		t.Fatal(name, outcome.Status, outcome.Code)
	}
}

func TestTheStopHaltsAndSaysWhoAsked(t *testing.T) {
	for owner, ended := range map[StopCommand]connector.SessionEnd{{Owner: true}: connector.EndedByOwner,
		{Owner: true, Change: true}: connector.EndedByChange, {}: connector.EndedByQuit} {
		w, s := connected(t)
		outcome := stop(t, s, context.Background(), owner)
		if outcome.Status != Done || outcome.Code != "" || w.running || w.binding != nil ||
			!slices.Equal(w.calls(), wholeStop) {
			t.Fatal(owner, outcome.Status, outcome.Code, w.calls())
		}
		if !slices.Equal(w.orders, []capability.CloseOrder{{Ended: ended, ClientGone: true}}) {
			t.Fatal(owner, w.orders)
		}
		// Quit asks again after an owner's Stop: nothing open is no error.
		if again := stop(t, s, context.Background(), StopCommand{}); again.Status != Done {
			t.Fatal(owner, again.Status, again.Code, w.calls())
		}
	}
}

// Under an original stop nothing is withdrawn and nothing is sent.
func TestTheStopIsRefusedWhileAnOriginalStopRestricts(t *testing.T) {
	for _, answer := range []string{"restricted"} {
		w, s := newWorld(t, "stopped")
		var refused Outcome
		w.hooks["open"] = func() {
			w.answers["original-stop"] = answer
			refused = stop(t, s, context.Background(), StopCommand{Owner: true})
			delete(w.answers, "original-stop")
		}
		started := run(t, s, StartCommand{})
		if refused.Status != Refused || refused.Code != string(connector.RefusedStopUnconfirmed) ||
			started.Status != Done || w.called("begin-stop") || w.called("close-session") {
			t.Fatal(answer, refused.Status, refused.Code, started.Status, started.Code, w.calls())
		}
	}
}

// Where no change is under way, waiting ends nothing: the owner is told so. A
// Quit is answered as before.
func TestTheOwnersStopOverAStrandedOriginalStopSaysThatItIsUnfinished(t *testing.T) {
	for name, row := range map[string]struct {
		journal string
		command StopCommand
		held    bool
		code    connector.Refusal
	}{
		"the owner":          {"restricted", StopCommand{Owner: true}, false, codeStopUnfinished},
		"a change under way": {"restricted", StopCommand{Owner: true}, true, connector.RefusedStopUnconfirmed},
		"a Quit":             {"restricted", StopCommand{}, false, connector.RefusedStopUnconfirmed},
	} {
		w, s := connected(t)
		w.answers["original-stop"], w.reserved = row.journal, row.held
		got := stop(t, s, context.Background(), row.command)
		if got.Status != Refused || got.Code != string(row.code) || !w.running || w.called("begin-stop") {
			t.Fatal(name, got.Status, got.Code, w.calls())
		}
	}
}

// The change that held the authority may end between the two looks: the Stop
// then goes on as over no original stop.
func TestTheStopGoesOnWhereTheChangeEndedMeanwhile(t *testing.T) {
	w, s := connected(t)
	w.answers["original-stop"] = "restricted"
	w.hooks["held"] = func() { delete(w.answers, "original-stop") }
	got := stop(t, s, context.Background(), StopCommand{Owner: true})
	if got.Status != Done || w.running {
		t.Fatal(got.Status, got.Code, w.calls())
	}
}

// What cannot be read forbids no Stop, the owner's or Quit's, also where the
// journal last knew of an original stop: what runs is stopped and closed, and a
// close that the dead store does not take leaves the Stop unconfirmed.
func TestAJournalThatCannotBeReadHoldsNoStop(t *testing.T) {
	for _, journal := range []string{"fail", "poisoned"} {
		for _, owner := range []bool{true, false} {
			w, s := connected(t)
			w.answers["original-stop"], w.answers["close-session"] = journal, "fail"
			unconfirmedStop(t, journal, stop(t, s, context.Background(), StopCommand{Owner: owner}))
			if w.running || !w.called("begin-stop") || !w.called("close-session") {
				t.Fatal(journal, owner, w.running, w.calls())
			}
		}
	}
}

// A journal that can no longer be read after a start was withdrawn holds the
// Stop back no more than one that never could.
func TestAJournalLostAfterTheWithdrawalStillHalts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := newWorld(t, "stopped")
		var stopped <-chan Outcome
		w.hooks["open"] = func() {
			// The answer of a look is taken before its hook: the second fails.
			w.hooks["original-stop"] = func() { w.answers["original-stop"] = "fail" }
			stopped = stopAside(t, s, context.Background(), StopCommand{Owner: true})
			synctest.Wait()
		}
		run(t, s, StartCommand{})
		outcome := <-stopped
		if outcome.Status != Done || !w.called("begin-stop") || !w.called("close-session") {
			t.Fatal(outcome.Status, outcome.Code, w.calls())
		}
	})
}

// A fresh session closes only its own session and touches no lifecycle marker,
// unless a start was under way.
func TestTheStopOfAFreshSession(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.fresh, w.binding = true, nil
	outcome := stop(t, s, context.Background(), StopCommand{Owner: true})
	if outcome.Status != Done || !slices.Equal(w.calls(), []string{"original-stop", "original-stop", "tunnel-stop", "close-session"}) {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}

	synctest.Test(t, func(t *testing.T) {
		w, s := newWorld(t, "stopped")
		w.fresh, w.binding = true, nil
		var stopped <-chan Outcome
		w.hooks["open"] = func() {
			stopped = stopAside(t, s, context.Background(), StopCommand{Owner: true})
			synctest.Wait()
		}
		run(t, s, StartCommand{})
		if outcome := <-stopped; outcome.Status != Done || !w.called("begin-stop") || !w.called("confirm-stop") {
			t.Fatal(outcome.Status, outcome.Code, w.calls())
		}
	})
}

// The Stop withdraws the start under way and waits for its end before it waits
// for the members: the start sends nothing more, and no other is admitted.
func TestTheStopWithdrawsTheStartUnderWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := newWorld(t, "stopped")
		var stopped <-chan Outcome
		var during Outcome
		w.hooks["open"] = func() {
			stopped = stopAside(t, s, context.Background(), StopCommand{Owner: true})
			synctest.Wait()
			if !slices.Equal(w.calls()[len(w.calls())-2:], []string{"closing", "begin-stop"}) {
				t.Error("the stop went past the start under way", w.calls())
			}
			during = run(t, s, StartCommand{Intent: connector.RepairByOwner})
		}
		started := run(t, s, StartCommand{})
		outcome := <-stopped
		if started.Status == Done || during.Code != string(connector.RefusedRunning) || outcome.Status != Done ||
			w.called("prepare") || w.called("start") || w.binding != nil {
			t.Fatal(started.Status, started.Code, during.Code, outcome.Status, outcome.Code, w.calls())
		}
		clear(w.hooks)
		if later := run(t, s, StartCommand{Intent: connector.RepairByOwner}); later.Status != Done {
			t.Fatal("a start after the Stop", later.Status, later.Code)
		}
	})
}

// A Stop which arrives while the lifecycle prepares outranks the preparation:
// the start is withdrawn, not one of an unconfirmed stop.
func TestAStopDuringThePreparationWithdrawsTheStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := newWorld(t, "stopped")
		var stopped <-chan Outcome
		w.hooks["prepare"] = func() {
			stopped = stopAside(t, s, context.Background(), StopCommand{Owner: true})
			synctest.Wait()
			if !w.called("begin-stop") {
				t.Error("no Stop of the lifecycle began", w.calls())
			}
		}
		started := run(t, s, StartCommand{})
		outcome := <-stopped
		if started.Status != Unknown || started.Code != string(connector.RefusedStart) || outcome.Status != Done ||
			w.called("start") || w.runtime(t) != nil {
			t.Fatal(started.Status, started.Code, outcome.Status, outcome.Code, w.calls())
		}
	})
}

// A recovery between its recorded stop and its new open opens nothing once a
// Stop is asked.
func TestAStopDuringARecoveryBetweenItsRecordAndItsOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s, original := lost(t)
		var stopped <-chan Outcome
		w.hooks["stopped"] = func() {
			stopped = stopAside(t, s, context.Background(), StopCommand{Owner: true})
			synctest.Wait()
		}
		recovered := recovery(t, s, RecoverCommand{Original: original})
		outcome := <-stopped
		if recovered.Status == Done || outcome.Status != Done || w.called("open") || w.count("close-session") != 2 {
			t.Fatal(recovered.Status, recovered.Code, outcome.Status, outcome.Code, w.calls())
		}
	})
}

// A second Stop joins the one under way and answers as it did.
func TestTwoStopsAtOnceSendOneClose(t *testing.T) {
	for _, fails := range []string{"", "close-session"} {
		synctest.Test(t, func(t *testing.T) {
			w, s := connected(t)
			if fails != "" {
				w.answers[fails] = "fail"
			}
			release := make(chan struct{})
			w.hooks["tunnel-stop"] = func() { <-release }
			first := stopAside(t, s, context.Background(), StopCommand{Owner: true})
			synctest.Wait()
			second := stopAside(t, s, context.Background(), StopCommand{})
			synctest.Wait()
			// A joiner whose own deadline passed is told unknown.
			late, cancel := context.WithCancel(context.Background())
			cancel()
			unconfirmedStop(t, "a late joiner", stop(t, s, late, StopCommand{}))
			close(release)
			a, b := <-first, <-second
			if a.Status != b.Status || a.Code != b.Code || (a.Status == Done) != (fails == "") ||
				w.count("close-session") != 1 || w.count("tunnel-stop") != 1 || w.count("begin-stop") != 1 {
				t.Fatal(fails, a.Status, b.Status, w.calls())
			}
		})
	}
}

// The owner's Stop that joins an update's saves the runtime as unknown as his
// own would, where only an earlier client keeps the halt from being confirmed.
func TestAnOwnersStopThatJoinsAnUpdatesSavesTheUnknownRuntime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := connected(t)
		w.answers["tunnel-stop"] = "held"
		release := make(chan struct{})
		w.hooks["tunnel-stop"] = func() { <-release }
		first := stopAside(t, s, context.Background(), StopCommand{Update: true})
		synctest.Wait()
		second := stopAside(t, s, context.Background(), StopCommand{Owner: true})
		synctest.Wait()
		close(release)
		a, b := <-first, <-second
		if a.Code != client.TunnelEarlierClient || b.Code != a.Code {
			t.Fatal(a.Code, b.Code, w.calls())
		}
		if runtime := w.runtime(t); runtime == nil || runtime.State != connector.RuntimeUnknown {
			t.Fatalf("saved as %+v", runtime)
		}
	})
}

// A Stop whose deadline passes at any step still ends what is owned, and is
// confirmed only where the deadline passed during the confirmation itself.
func TestTheDeadlineOfQuitReachedInEachStep(t *testing.T) {
	for _, step := range []string{"closing", "begin-stop", "wait-stop", "tunnel-stop", "close-session", "confirm-stop"} {
		w, s := connected(t)
		ctx, cancel := context.WithCancel(context.Background())
		w.hooks[step] = cancel
		outcome := stop(t, s, ctx, StopCommand{})
		if !w.called("tunnel-stop") || !w.called("close-session") || w.running {
			t.Fatal(step, "left what it owns", w.calls())
		}
		if step == "confirm-stop" {
			if outcome.Status != Done {
				t.Fatal(step, outcome.Status, outcome.Code, w.calls())
			}
			continue
		}
		unconfirmedStop(t, step, outcome)
		if w.called("confirm-stop") {
			t.Fatal(step, "confirmed after its deadline", w.calls())
		}
	}

	// And while it waits for a start which does not end.
	synctest.Test(t, func(t *testing.T) {
		w, s := newWorld(t, "stopped")
		release := make(chan struct{})
		w.hooks["open"] = func() { <-release }
		started := make(chan Outcome, 1)
		go func() { started <- run(t, s, StartCommand{}) }()
		synctest.Wait()
		ctx, cancel := context.WithCancel(context.Background())
		stopped := stopAside(t, s, ctx, StopCommand{})
		synctest.Wait()
		if w.called("tunnel-stop") {
			t.Fatal("the start under way was not waited for", w.calls())
		}
		cancel()
		unconfirmedStop(t, "a start that does not end", <-stopped)
		if !w.called("tunnel-stop") || !w.called("close-session") || w.called("wait-stop") || w.called("confirm-stop") {
			t.Fatal(w.calls())
		}
		close(release)
		<-started
	})
}

func TestAStopThatCannotEndWhatIsOwnedIsUnknown(t *testing.T) {
	for _, fails := range []string{"begin-stop", "wait-stop", "tunnel-stop", "close-session", "confirm-stop"} {
		w, s := connected(t)
		w.answers[fails] = "fail"
		for range 2 {
			unconfirmedStop(t, fails, stop(t, s, context.Background(), StopCommand{Owner: true}))
		}
		if !w.called("tunnel-stop") || !w.called("close-session") || fails != "confirm-stop" && w.called("confirm-stop") {
			t.Fatal(fails, w.calls())
		}
	}
}

// A halt which waits for another gives up once its caller is withdrawn, and a
// free turn is taken whatever became of the caller.
func TestAHaltThatWaitsYieldsToItsWithdrawal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := connected(t)
		ctx, cancel := context.WithCancel(context.Background())
		s.turn.lock()
		yielded := make(chan halting, 1)
		go func() {
			_, end := s.halt(ctx, connector.EndedByLoss, new(connector.StartRevision))
			yielded <- end
		}()
		synctest.Wait()
		cancel()
		if end := <-yielded; end != haltYielded || len(w.calls()) != 0 {
			t.Fatal(end, w.calls())
		}
		s.turn.unlock()
		if _, end := s.halt(ctx, connector.EndedByLoss, new(connector.StartRevision)); end != haltConfirmed {
			t.Fatal(end, w.calls())
		}
	})
}

// A repair which finds the Stop's turn taken opens nothing.
func TestARepairYieldsToTheStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := connected(t)
		var repaired Outcome
		done := make(chan struct{})
		s.turn.lock()
		go func() {
			defer close(done)
			repaired = run(t, s, StartCommand{Intent: connector.RepairByOwner})
		}()
		synctest.Wait()
		stopped := stopAside(t, s, context.Background(), StopCommand{Owner: true})
		synctest.Wait()
		<-done
		s.turn.unlock()
		outcome := <-stopped
		if repaired.Status != Refused || repaired.Code != string(connector.RefusedStart) || outcome.Status != Done ||
			w.called("open") || w.count("close-session") != 1 {
			t.Fatal(repaired.Status, repaired.Code, outcome.Status, w.calls())
		}
	})
}

func halted(t *testing.T, s *Service, command HaltCommand) *HaltResult {
	t.Helper()
	result, err := s.Halt(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestAHaltUnderAnOriginalStop(t *testing.T) {
	admitted := func(context.Context) bool { return true }
	for name, command := range map[string]struct {
		holds   bool
		command HaltCommand
	}{
		"without holds":  {false, HaltCommand{Parent: "parent", Admit: admitted}},
		"without parent": {true, HaltCommand{Admit: admitted}},
		"without admit":  {true, HaltCommand{Parent: "parent"}},
		"not admitted":   {true, HaltCommand{Parent: "parent", Admit: func(context.Context) bool { return false }}},
	} {
		w, s := connected(t)
		w.reserved, w.claimed = command.holds, command.holds
		if got := halted(t, s, command.command); got.Confirmed || len(w.calls()) != 0 {
			t.Fatal(name, got.Confirmed, w.calls())
		}
	}
	// A check has the slot, not the caller.
	beside, stops := connected(t)
	beside.reserved, beside.shared = true, true
	if got := halted(t, stops, HaltCommand{Parent: "parent", Admit: admitted}); got.Confirmed || len(beside.calls()) != 0 {
		t.Fatal("beside a check", got.Confirmed, beside.calls())
	}
	// Nobody can say that the reservation is the caller's.
	unowned, unproved := connected(t)
	unowned.ownerless, unowned.claimed = true, true
	if got := halted(t, unproved, HaltCommand{Parent: "parent", Admit: admitted}); got.Confirmed || len(unowned.calls()) != 0 {
		t.Fatal("without an owner", got.Confirmed, unowned.calls())
	}
	w, s := connected(t)
	w.reserved, w.claimed = true, true
	got := halted(t, s, HaltCommand{Parent: "parent", Admit: admitted})
	// The journal restricts by itself: it is not read for its own stop.
	if !got.Confirmed || got.Revision != w.revision() || !got.Closure.Closed ||
		!slices.Equal(w.calls(), wholeStop[2:]) ||
		!slices.Equal(w.orders, []capability.CloseOrder{{Ended: connector.EndedByChange, OriginalStopParent: "parent", ClientGone: true}}) {
		t.Fatal(got, w.calls(), w.orders)
	}
}

// A Stop asked while an original stop is being recorded waits for that halt and
// then finds the journal restricted: it sends no close of its own.
func TestAStopDoesNotRunBetweenTheRecordOfAnOriginalStopAndItsClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := connected(t)
		w.reserved, w.claimed = true, true
		var stopped <-chan Outcome
		got := halted(t, s, HaltCommand{Parent: "parent", Admit: func(context.Context) bool {
			stopped = stopAside(t, s, context.Background(), StopCommand{Owner: true})
			synctest.Wait()
			w.answers["original-stop"] = "restricted"
			return true
		}})
		outcome := <-stopped
		if !got.Confirmed || outcome.Status != Refused || w.count("close-session") != 1 || w.count("begin-stop") != 1 {
			t.Fatal(got.Confirmed, outcome.Status, outcome.Code, w.calls())
		}
	})
}

func TestAStopIsConfirmedOnlyWhenEveryStepAnswered(t *testing.T) {
	// The closing is announced before the durable Stop and taken back where the
	// stop failed.
	whole := []string{"original-stop", "closing", "begin-stop", "wait-stop", "tunnel-stop", "close-session",
		"confirm-stop"}
	failed := func(calls []string) []string { return append(slices.Clone(calls), "closing-back") }
	for _, c := range []struct {
		fails   string
		stopped bool
		calls   []string
	}{
		{"", true, whole},
		{"begin-stop", false, []string{"original-stop", "closing", "begin-stop", "tunnel-stop", "close-session",
			"closing-back"}},
		{"wait-stop", false, failed(whole[:6])},
		{"tunnel-stop", false, failed(whole[:6])},
		{"close-session", false, failed(whole[:6])},
		{"confirm-stop", false, failed(whole)},
		{"original-stop", true, whole},
	} {
		w, s := newWorld(t, "ready")
		if c.fails != "" {
			w.answers[c.fails] = "fail"
		}
		want := haltUnconfirmed
		if c.stopped {
			want = haltConfirmed
		}
		if _, end := s.halt(context.Background(), connector.EndedByLoss, new(connector.StartRevision)); end != want || !slices.Equal(w.calls(), c.calls) {
			t.Fatal(c.fails, end, w.calls())
		}
	}
}

func TestAFreshSessionClosesOnlyItsOwnSession(t *testing.T) {
	for running, want := range map[bool][]string{
		false: {"original-stop", "close-session"},
		true:  {"original-stop", "closing", "begin-stop", "wait-stop", "tunnel-stop", "close-session", "confirm-stop"},
	} {
		w, s := newWorld(t, "ready")
		w.fresh, w.running = true, running
		if _, end := s.halt(context.Background(), connector.EndedByLoss, new(connector.StartRevision)); end != haltConfirmed || !slices.Equal(w.calls(), want) {
			t.Fatal(running, w.calls())
		}
		// The close is told that the endpoint has no reader left, however the
		// session came to halt.
		if len(w.orders) != 1 || !w.orders[0].ClientGone {
			t.Fatal(running, w.orders)
		}
	}
}

// A halt which is not the ordinary Stop asks nothing of the tunnel: the client's
// lock alone says whether the endpoint's files have a reader, and no file goes
// over an unresolved tunnel. Its own end does not hang on either.
func TestAFreshSessionsHaltKeepsAnEndpointWhichMayHaveAReader(t *testing.T) {
	for name, arrange := range map[string]func(*world){
		"a client that holds the lock": func(w *world) { w.held = true },
		"an unresolved tunnel":         func(w *world) { w.unresolved = true },
	} {
		w, s := newWorld(t, "ready")
		w.fresh = true
		arrange(w)
		if _, end := s.halt(context.Background(), connector.EndedByLoss, new(connector.StartRevision)); end != haltConfirmed ||
			!slices.Equal(w.calls(), []string{"original-stop", "close-session"}) {
			t.Fatal(name, end, w.calls())
		}
		if len(w.orders) != 1 || w.orders[0].ClientGone {
			t.Fatal(name, w.orders)
		}
	}
}

func TestHaltProbesOnlyAKnownHostWithAResolvedTunnel(t *testing.T) {
	for _, test := range []struct {
		known, unresolved, probed bool
	}{
		{false, false, false},
		{true, true, false},
		{true, false, true},
	} {
		w, s := newWorld(t, "ready")
		w.fresh, w.unresolved = true, test.unresolved
		asked, probed := false, false
		s.deps.Root = func() (string, bool) {
			asked = true
			return "root", test.known
		}
		s.deps.Held = func(root string) bool {
			probed = true
			if root != "root" {
				t.Fatalf("unexpected root %q", root)
			}
			return false
		}
		_, end := s.halt(context.Background(), connector.EndedByLoss, new(connector.StartRevision))
		if end != haltConfirmed || asked == test.unresolved || probed != test.probed ||
			len(w.orders) != 1 || w.orders[0].ClientGone != test.probed {
			t.Fatalf("%+v: asked=%v probed=%v end=%v orders=%v", test, asked, probed, end, w.orders)
		}
	}
}

// The close is told that the endpoint has no reader left only when the members
// have left and the tunnel's owner has proven its client gone.
func TestAnUnprovenHaltKeepsTheEndpoint(t *testing.T) {
	for _, step := range []string{"wait-stop", "tunnel-stop"} {
		w, s := connected(t)
		w.answers[step] = "fail"
		unconfirmedStop(t, step, stop(t, s, context.Background(), StopCommand{Owner: true}))
		if len(w.orders) != 1 || w.orders[0].ClientGone {
			t.Fatal(step, w.orders)
		}
	}
}

// A fresh session owns no tunnel, and yet an earlier run may have left a client:
// only the tunnel's owner can say that it ended.
func TestTheStopOfAFreshSessionIsUnknownWhileAClientIsLeft(t *testing.T) {
	for source, command := range map[string]StopCommand{
		capability.LogOwner: {Owner: true}, capability.LogFarol: {Owner: true, Renewed: true},
	} {
		w, s := newWorld(t, "stopped")
		w.fresh, w.answers["tunnel-stop"] = true, "held"
		result, err := s.Stop(context.Background(), command)
		if err != nil || !result.Left || !w.called("tunnel-stop") || !w.called("close-session") ||
			result.Status != Unknown || result.Code != client.TunnelEarlierClient {
			t.Fatal(source, result, err, w.calls())
		}
		w.wrote(t, opened(source, capability.LogStop),
			closed(capability.LogStop, capability.ConnectorEnd{Code: client.TunnelEarlierClient, Lost: true}))
		clear(w.answers)
		// It binds no start of the owner, which asks the client's lock itself.
		if made := run(t, s, StartCommand{}); made.Status != Done {
			t.Fatal(source, made.Status, made.Code, w.calls())
		}
	}
}

// The Stop that finishes it has its row, although nothing runs in this process.
func TestTheStopAfterAClientWasLeftTellsItsEnd(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.fresh, w.answers["tunnel-stop"] = true, "held"
	first, err := s.Stop(context.Background(), StopCommand{Owner: true})
	if err != nil || !first.Left {
		t.Fatal(first, err, w.calls())
	}
	clear(w.answers)
	w.rows = nil
	if outcome := stop(t, s, context.Background(), StopCommand{Owner: true, Since: &first.Begun}); outcome.Status != Done {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	w.wrote(t, opened(capability.LogFarol, capability.LogStop), closed(capability.LogStop, capability.ConnectorEnd{}))
}

// A lock that could not be asked says nothing about a client that was left: the
// Stop binds the starts until a later one is confirmed.
func TestAFreshSessionsStopThatLearnsNothingOfTheLockBindsTheStarts(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.fresh, w.answers["tunnel-stop"] = true, "fail"
	result, err := s.Stop(context.Background(), StopCommand{Owner: true})
	if err != nil || result.Left || s.confirmed(context.Background()) {
		t.Fatal(result, err, w.calls())
	}
	unconfirmedStop(t, "not asked", result.Outcome)
	w.wrote(t, opened(capability.LogOwner, capability.LogStop),
		closed(capability.LogStop, capability.ConnectorEnd{Code: string(connector.RefusedStopUnconfirmed), Lost: true}))
	clear(w.answers)
	if outcome := stop(t, s, context.Background(), StopCommand{Owner: true}); outcome.Status != Done || !s.confirmed(context.Background()) {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

// An unresolved start of this process is no client that was left: its Stop binds
// the starts after it.
func TestAStopOverAnUnresolvedStartIsNotOneOfAClientThatWasLeft(t *testing.T) {
	for answer, code := range map[string]string{"fail": string(connector.RefusedStopUnconfirmed), "held": client.TunnelEarlierClient} {
		w, s := newWorld(t, "stopped")
		w.fresh, w.answers["tunnel-stop"] = true, answer
		s.lose()
		result, err := s.Stop(context.Background(), StopCommand{Owner: true})
		if err != nil || result.Left || s.confirmed(context.Background()) || result.Status != Unknown || result.Code != code {
			t.Fatal(answer, result, err, w.calls())
		}
	}
}

// Where only an earlier client keeps a halt from being confirmed, its answer and
// its row say so; anything else that failed beside it is a plain unconfirmed
// stop.
func TestAHaltThatAnEarlierClientHoldsSaysSo(t *testing.T) {
	const earlier = client.TunnelEarlierClient
	row := func(source string) []string {
		return []string{
			opened(source, capability.LogStop), closed(capability.LogStop, capability.ConnectorEnd{Code: earlier, Lost: true}),
		}
	}
	for name, fresh := range map[string]bool{"the whole way": false, "a fresh session": true} {
		w, s := newWorld(t, "stopped")
		w.fresh, w.answers["tunnel-stop"] = fresh, "held"
		if outcome := stop(t, s, context.Background(), StopCommand{Owner: true}); outcome.Status != Unknown || outcome.Code != earlier {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}
		w.wrote(t, row(capability.LogOwner)...)
		// The next Stop is done once the client is gone.
		clear(w.answers)
		if outcome := stop(t, s, context.Background(), StopCommand{Owner: true}); outcome.Status != Done {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}

		w, s = newWorld(t, "stopped")
		w.fresh, w.answers["tunnel-stop"], w.answers["close-session"] = fresh, "held", "fail"
		unconfirmedStop(t, name, stop(t, s, context.Background(), StopCommand{Owner: true}))
	}

	w, s := newWorld(t, "stopped")
	w.reserved, w.claimed, w.answers["tunnel-stop"] = true, true, "held"
	drained, err := s.Drain(context.Background(), DrainCommand{})
	if err != nil || drained.Status != Unknown || drained.Code != earlier {
		t.Fatal(drained, err)
	}

	w, s = newWorld(t, "ready")
	w.running, w.answers["tunnel-stop"] = true, "held"
	if outcome := run(t, s, StartCommand{Intent: connector.RepairByOwner}); outcome.Status != Unknown || outcome.Code != earlier {
		t.Fatal("a repair", outcome.Status, outcome.Code, w.calls())
	}

	w, s = newWorld(t, "stopped")
	w.answers["start"] = "held"
	if outcome := run(t, s, StartCommand{}); outcome.Status != Unknown || outcome.Code != earlier {
		t.Fatal("a start", outcome.Status, outcome.Code, w.calls())
	}
}

// The Stop Farol asks by itself runs only where nothing was begun since the
// answer it finishes, and nothing is under way; it is Farol's in the log.
func TestTheSecondStopRunsOnlyWhereNothingWasBegunSince(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.answers["tunnel-stop"] = "held"
	first := stop(t, s, context.Background(), StopCommand{Owner: true})
	if first.Code != client.TunnelEarlierClient || first.Begun != 0 {
		t.Fatal(first.Code, first.Begun)
	}
	clear(w.answers)
	since := func(begun uint64) Outcome {
		return stop(t, s, context.Background(), StopCommand{Owner: true, Since: &begun})
	}
	// A start begun since that was refused and did nothing leaves the Stop owed.
	refusedStart := run(t, s, StartCommand{})
	if refusedStart.Begun != 1 || refusedStart.Status != Refused {
		t.Fatal(refusedStart.Status, refusedStart.Code, refusedStart.Begun)
	}
	w.rows = nil
	if outcome := since(first.Begun); outcome.Status != Done || outcome.Begun != 1 {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	w.wrote(t, opened(capability.LogFarol, capability.LogStop), closed(capability.LogStop, capability.ConnectorEnd{}))
	// One that did something ends it: nothing is asked.
	if started := run(t, s, StartCommand{}); started.Status != Done {
		t.Fatal(started.Status, started.Code)
	}
	asked := len(w.calls())
	if outcome := since(first.Begun); outcome.Status != Refused || len(w.calls()) != asked {
		t.Fatal(outcome.Status, outcome.Code, w.calls()[asked:])
	}

	// And not beside a start under way.
	w, s = newWorld(t, "stopped")
	waiting := make(chan struct{})
	w.hooks["lock-held"] = func() { close(waiting) }
	started := make(chan struct{})
	go func() {
		defer close(started)
		_, _ = s.Start(context.Background(), StartCommand{})
	}()
	<-waiting
	one := uint64(1)
	if outcome := stop(t, s, context.Background(), StopCommand{Owner: true, Since: &one}); outcome.Code != string(connector.RefusedRunning) || w.called("tunnel-stop") {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	<-started
}

// A start that waits for an earlier client's lock is woken by the Stop, which
// waits for that start before it asks the tunnel.
func TestTheStopWakesAStartThatWaitsForTheLock(t *testing.T) {
	w, s := newWorld(t, "stopped")
	waiting := make(chan struct{})
	w.hooks["lock-held"] = func() { close(waiting) }
	started := make(chan Outcome, 1)
	go func() {
		result, err := s.Start(context.Background(), StartCommand{})
		if err == nil {
			started <- result.Outcome
		}
		close(started)
	}()
	<-waiting
	if outcome := stop(t, s, context.Background(), StopCommand{Owner: true}); outcome.Status != Done {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	<-started
	if w.called("waited-out") || w.called("start") || !w.called("tunnel-stop") {
		t.Fatal(w.calls())
	}
}

// A Stop that nobody confirmed restricts every start but a repair, which
// confirms it: the fresh session's short way is closed until then.
func TestAStopNobodyConfirmedRestrictsAPlainStart(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		w, s := newWorld(t, "ready")
		w.running, w.fresh = true, fresh
		w.answers["wait-stop"] = "fail"
		repair := run(t, s, StartCommand{Intent: connector.RepairByOwner})
		if repair.Code != string(connector.RefusedStopUnconfirmed) || w.running || w.binding != nil {
			t.Fatal(fresh, repair.Code, w.calls())
		}
		clear(w.answers)
		for _, command := range []StartCommand{{}, {Intent: connector.ResumeAtLaunch}} {
			w.events = nil
			next := run(t, w.service(), command)
			if next.Status != Refused || next.Code != string(connector.RefusedStopUnconfirmed) ||
				!slices.Equal(w.calls(), []string{"original-stop"}) {
				t.Fatal(fresh, next.Status, next.Code, w.calls())
			}
		}
		w.events = nil
		if again := run(t, s, StartCommand{Intent: connector.RepairByOwner}); again.Status != Done || !w.called("confirm-stop") {
			t.Fatal(fresh, again.Status, again.Code, w.calls())
		}
	}
	w, s := newWorld(t, "stopped")
	w.answers["unconfirmed"] = "unreadable"
	if next := run(t, s, StartCommand{}); next.Code != string(connector.RefusedStopUnconfirmed) || w.called("open") {
		t.Fatal(next.Code, w.calls())
	}
}

const (
	stopRow        = "You connection.stop pending"
	stopDone       = `connection.stop "" false`
	stopUnanswered = `connection.stop "CONNECTOR_STOP_UNCONFIRMED" true`
)

// A drain is looked at again and again: one which asks nothing must leave
// nothing, or its rows would evict the history.
func TestRepeatedRefusedLooksWriteNoRow(t *testing.T) {
	for name, given := range map[string]func(*world){
		"without the holds": func(*world) {},
		"an original stop":  func(w *world) { w.reserved, w.claimed, w.answers["original-stop"] = true, true, "restricted" },
		"an unread journal": func(w *world) { w.reserved, w.claimed, w.answers["original-stop"] = true, true, "fail" },
		"recorded meanwhile": func(w *world) {
			w.reserved, w.claimed = true, true
			// The second look is the halt's own.
			w.hooks["original-stop"] = func() { w.answers["original-stop"] = "restricted" }
		},
	} {
		w, s := connected(t)
		given(w)
		for range 3 {
			clear(w.answers)
			if name == "an original stop" {
				w.answers["original-stop"] = "restricted"
			} else if name == "an unread journal" {
				w.answers["original-stop"] = "fail"
			}
			if outcome := drained(t, s, context.Background()); outcome.Status != Refused || outcome.Code == "" {
				t.Fatal(name, outcome.Status, outcome.Code)
			}
		}
		w.wrote(t)
		if w.called("begin-stop") || w.called("close-session") {
			t.Fatal(name, w.calls())
		}
	}
	w, s := connected(t)
	w.answers["original-stop"] = "restricted"
	stop(t, s, context.Background(), StopCommand{Owner: true})
	w.wrote(t)
}

func TestTheRowOfAStopSaysWhatItCameTo(t *testing.T) {
	for name, one := range map[string]struct {
		drain, owner bool
	}{"the owner's": {owner: true}, "a drain's": {drain: true}} {
		for fails, end := range map[string]string{"": stopDone, "close-session": stopUnanswered, "tunnel-stop": stopUnanswered} {
			w, s := connected(t)
			w.reserved, w.claimed = one.drain, one.drain
			w.answers[fails] = "fail"
			// The row is opened before the first effect.
			w.hooks["row"] = func() {
				if w.called("closing") {
					t.Error("a row opened after the halt began", w.calls())
				}
			}
			if one.drain {
				drained(t, s, context.Background())
			} else {
				stop(t, s, context.Background(), StopCommand{Owner: one.owner})
			}
			t.Log(name, fails)
			w.wrote(t, stopRow, end)
		}
	}
}

const farols = "Setup connection.stop pending"

// Farol's Stop that the owner joins has the owner's row. Where its own is open
// already, his is beside it and ends as it does.
func TestTheOwnerWhoJoinsFarolsStopHasARow(t *testing.T) {
	for _, one := range []struct {
		name, held, fails string
		second            StopCommand
		rows              []string
	}{
		{"before the row", "original-stop", "", StopCommand{Owner: true}, []string{stopRow, stopDone}},
		{"after it", "tunnel-stop", "", StopCommand{Owner: true}, []string{farols, stopRow, stopDone, stopDone}},
		{"after it, not confirmed", "tunnel-stop", "close-session", StopCommand{Owner: true}, []string{farols, stopRow, stopUnanswered, stopUnanswered}},
		{"asked anew by Farol", "tunnel-stop", "", StopCommand{Owner: true, Renewed: true}, []string{farols, stopDone}},
		{"Farol's own", "original-stop", "", StopCommand{}, []string{farols, stopDone}},
	} {
		t.Run(one.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, s := connected(t)
				if one.fails != "" {
					w.answers[one.fails] = "fail"
				}
				release := make(chan struct{})
				w.hooks[one.held] = func() { <-release }
				first := stopAside(t, s, context.Background(), StopCommand{})
				synctest.Wait()
				second := stopAside(t, s, context.Background(), one.second)
				synctest.Wait()
				third := stopAside(t, s, context.Background(), one.second)
				synctest.Wait()
				close(release)
				if a, b, c := <-first, <-second, <-third; a.Status != b.Status || a.Status != c.Status || w.count("close-session") != 1 {
					t.Fatal(a.Status, b.Status, c.Status, w.calls())
				}
				synctest.Wait()
				w.wrote(t, one.rows...)
			})
		})
	}
}

// Quit's Stop and a recovery's halt are Farol's own.
func TestQuitAndARecoveryHaveARowOfFarols(t *testing.T) {
	w, s := connected(t)
	stop(t, s, context.Background(), StopCommand{})
	w.wrote(t, farols, stopDone)

	w, s, original := lost(t)
	recovery(t, s, RecoverCommand{Original: original})
	w.wrote(t, farols, stopDone)
}

// A fresh session's short way and the halt of an original stop write no row.
func TestAStopWithoutARow(t *testing.T) {
	for _, owner := range []bool{true, false} {
		w, s := newWorld(t, "stopped")
		w.fresh, w.binding = true, nil
		stop(t, s, context.Background(), StopCommand{Owner: owner})
		w.wrote(t)
	}

	w, s := connected(t)
	w.reserved, w.claimed = true, true
	halted(t, s, HaltCommand{Parent: "parent", Admit: func(context.Context) bool { return true }})
	w.wrote(t)
}

// A Stop whose begin failed leaves no marker: a recovery, a plain start and the
// next Stop still see that nobody confirmed it.
func TestAStopWhoseBeginFailedIsNotForgotten(t *testing.T) {
	w, s, original := lost(t)
	w.fresh = true
	w.answers["begin-stop"], w.answers["close-session"] = "fail", "fail"
	unconfirmedStop(t, "the first", stop(t, s, context.Background(), StopCommand{Owner: true}))
	clear(w.answers)

	recovered := recovery(t, s, RecoverCommand{Original: original}).Outcome
	started := run(t, s, StartCommand{})
	for name, got := range map[string]Outcome{"a recovery": recovered, "a plain start": started} {
		if got.Status != Refused || got.Code != string(connector.RefusedStopUnconfirmed) {
			t.Fatal(name, got.Status, got.Code, w.calls())
		}
	}
	w.events = nil
	if again := stop(t, s, context.Background(), StopCommand{Owner: true}); again.Status != Done ||
		!slices.Equal(w.calls(), wholeStop) {
		t.Fatal(again.Status, again.Code, w.calls())
	}
	// Confirmed, the short way is open again.
	w.events = nil
	stop(t, s, context.Background(), StopCommand{Owner: true})
	if !slices.Equal(w.calls(), []string{"original-stop", "original-stop", "tunnel-stop", "close-session"}) {
		t.Fatal(w.calls())
	}
}

// An admitted original stop takes the whole way even where the short one stands
// open: that one sends no close, and the journal's entry would stay for ever.
func TestAnAdmittedOriginalStopTakesTheWholeWay(t *testing.T) {
	w, s := newWorld(t, "ready")
	w.fresh, w.reserved, w.claimed = true, true, true
	got := halted(t, s, HaltCommand{Parent: "parent", Admit: func(context.Context) bool { return true }})
	if !got.Confirmed || !got.Closure.Closed || w.count("close-session") != 1 || !w.called("confirm-stop") ||
		!slices.Equal(w.orders, []capability.CloseOrder{{Ended: connector.EndedByChange, OriginalStopParent: "parent", ClientGone: true}}) {
		t.Fatal(got.Confirmed, w.calls(), w.orders)
	}
}

func stoppedIdle(t *testing.T, s *Service) StopIdleResult {
	t.Helper()
	result, err := s.StopIdle(context.Background(), StopIdleCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return *result
}

func TestTheStopOfAnIdleConnectorAsksOnlyWhereNothingRestricts(t *testing.T) {
	for name, given := range map[string]func(*world){
		"without the reservation": func(w *world) { w.reserved = false },
		"without its owner":       func(w *world) { w.reserved, w.ownerless = false, true },
		"an original stop":        func(w *world) { w.answers["original-stop"] = "restricted" },
		"an unread journal":       func(w *world) { w.answers["original-stop"] = "fail" },
		"a tunnel that runs":      func(w *world) { w.running = true },
	} {
		w, s := newWorld(t, "ready")
		w.reserved = true
		given(w)
		if got := stoppedIdle(t, s); got.Asked || got.Confirmed || w.called("begin-stop") {
			t.Fatal(name, got, w.calls())
		}
	}
	w, s := newWorld(t, "ready")
	w.reserved = true
	if got := stoppedIdle(t, s); !got.Asked || !got.Confirmed ||
		!slices.Equal(w.calls(), []string{"original-stop", "begin-stop", "confirm-stop"}) {
		t.Fatal(got, w.calls())
	}
}

// One that is not confirmed is remembered as a halt's is, and a later confirmed
// one does not clear what only a halt ends.
func TestAnUnconfirmedIdleStopIsNotForgotten(t *testing.T) {
	for _, fails := range []string{"begin-stop", "confirm-stop"} {
		w, s := newWorld(t, "stopped")
		w.reserved, w.answers[fails] = true, "fail"
		if got := stoppedIdle(t, s); !got.Asked || got.Confirmed {
			t.Fatal(fails, got, w.calls())
		}
		clear(w.answers)
		if got := stoppedIdle(t, s); !got.Confirmed {
			t.Fatal(fails, got, w.calls())
		}
		w.reserved = false
		if next := run(t, s, StartCommand{}); next.Code != string(connector.RefusedStopUnconfirmed) || w.called("open") {
			t.Fatal(fails, next.Status, next.Code, w.calls())
		}
	}
}

// A check that was never ended locks neither the owner's Stop nor Quit's or an
// update's out: the Stop ends its hold. A refused Stop leaves it alone.
func TestAStopEndsTheHoldOfACheck(t *testing.T) {
	for _, owner := range []bool{true, false} {
		w, s := connected(t)
		w.shared = true
		if result, err := s.Stop(context.Background(), StopCommand{Owner: owner}); err != nil || result.Status != Done || w.running || w.shared {
			t.Fatal(owner, result, err, w.shared)
		}
	}
	w, s := connected(t)
	w.shared, w.answers["original-stop"] = true, "restricted"
	if result, err := s.Stop(context.Background(), StopCommand{Owner: true}); err != nil || result.Status != Refused || !w.shared {
		t.Fatal("refused", result, err, w.shared)
	}
	// A start only answers that the slot is taken.
	w, s = newWorld(t, "stopped")
	w.shared = true
	if outcome := run(t, s, StartCommand{}); outcome.Status != Refused || outcome.Code != string(connector.RefusedRunning) || !w.shared {
		t.Fatal("a start", outcome.Status, outcome.Code, w.shared)
	}
}

// The owner's Stop that an earlier client holds saves the runtime as unknown, so
// that nothing later gives it back. Quit's and an update's leave it.
func TestAnOwnersStopThatAnEarlierClientHoldsSavesTheRuntimeAsUnknown(t *testing.T) {
	for name, command := range map[string]StopCommand{"the owner's": {Owner: true}, "Quit's": {}, "an update's": {Update: true}} {
		w, s := newWorld(t, "ready")
		w.running, w.answers["tunnel-stop"] = true, "held"
		outcome := stop(t, s, context.Background(), command)
		if outcome.Code != client.TunnelEarlierClient || settings.Unsettled(w.document) != command.Owner || outcome.Document != w.document {
			t.Fatal(name, outcome.Code, w.calls())
		}
	}
}
