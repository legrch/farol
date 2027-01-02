package start

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestWithdrawWithNothingUnderWayIsSettled(t *testing.T) {
	_, s := newWorld(t, "stopped")
	select {
	case <-s.withdraw():
	default:
		t.Fatal("nothing is under way")
	}
}

// A Stop may come before the reservation or the slot is taken. The attempt it
// finds there is cancelled, and Settled closes only after it ended.
func TestAWithdrawalBeforeAdmissionEndsTheAttempt(t *testing.T) {
	start := func(intent connector.StartIntent) func(*testing.T, *Capability, transport) capabilityport.ConnectionAnswer {
		return func(t *testing.T, s *Capability, _ transport) capabilityport.ConnectionAnswer {
			return run(t, s, intent)
		}
	}
	recover := func(t *testing.T, s *Capability, original transport) capabilityport.ConnectionAnswer {
		return recovery(t, s, original).ConnectionAnswer
	}
	for name, c := range map[string]struct {
		during string
		held   bool
		run    func(*testing.T, *Capability, transport) capabilityport.ConnectionAnswer
	}{
		"a start at its reservation":    {"hold", false, start(connector.RepairByOwner)},
		"a start at its slot":           {"claim", false, start(connector.RepairByOwner)},
		"a held start":                  {"held", true, start(connector.RepairWithKey)},
		"a recovery at its first look":  {"held", false, recover},
		"a recovery at its reservation": {"hold", false, recover},
		"a recovery at its slot":        {"claim", false, recover},
	} {
		t.Run(name, func(t *testing.T) {
			w, s, original := lost(t)
			w.reserved, w.claimed = c.held, c.held
			var settled <-chan struct{}
			w.hooks[c.during] = func() {
				if settled != nil {
					return
				}
				settled = s.withdraw()
				select {
				case <-settled:
					t.Error("settled before the attempt ended")
				default:
				}
			}
			outcome := c.run(t, s, original)
			if settled == nil {
				t.Fatal("nothing was withdrawn", w.calls())
			}
			select {
			case <-settled:
			default:
				t.Error("not settled after the attempt ended")
			}
			// The original stop may be read; nothing is sent or written.
			sent := slices.DeleteFunc(w.calls(), func(event string) bool { return event == "original-stop" })
			if outcome.Status != connector.RecordRefused || len(sent) != 0 {
				t.Fatal(outcome.Status, outcome.Code, sent)
			}
			clear(w.hooks)
			w.reserved, w.claimed = false, false
			if later := run(t, s, connector.RepairByOwner); later.Status != connector.RecordDone {
				t.Fatal("a later start is not admitted", later.Status, later.Code)
			}
		})
	}
}

// The limit question waits behind the session's work. A Stop withdraws the
// start and so ends the wait: nothing is stopped and nothing is opened.
func TestAWithdrawalEndsAWaitingLimitQuestion(t *testing.T) {
	w, s, _ := lost(t)
	w.hooks["limit"] = func() {
		s.withdraw()
	}
	outcome := run(t, s, connector.RepairByOwner)
	if outcome.Status != connector.RecordRefused || outcome.Code != string(domain.ErrConnectorStart) ||
		!w.running || len(w.orders) != 0 || len(w.opened) != 0 {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

// A halt which waits for another gives up once its caller is withdrawn, and a
// free turn is taken whatever became of the caller.
func TestAHaltThatWaitsYieldsToItsWithdrawal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, s := connected(t)
		ctx, cancel := context.WithCancel(context.Background())
		s.turn.Lock()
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
		s.turn.Unlock()
		if _, end := s.halt(ctx, connector.EndedByLoss, new(connector.StartRevision)); end != haltConfirmed {
			t.Fatal(end, w.calls())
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
		known      bool
		unresolved bool
		probed     bool
	}{
		{false, false, false},
		{true, true, false},
		{true, false, true},
	} {
		w, s := newWorld(t, "ready")
		w.fresh, w.unresolved = true, test.unresolved
		asked, probed := false, false
		s.deps.Root = directory(func() (string, bool) {
			asked = true
			return "root", test.known
		})
		s.deps.Lock = lockState(func(root string) bool {
			probed = true
			if root != "root" {
				t.Fatalf("unexpected root %q", root)
			}
			return false
		})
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
		unconfirmedStop(t, step, stop(t, s, context.Background(), capabilityport.ConnectionStop{Owner: true}))
		if len(w.orders) != 1 || w.orders[0].ClientGone {
			t.Fatal(step, w.orders)
		}
	}
}
