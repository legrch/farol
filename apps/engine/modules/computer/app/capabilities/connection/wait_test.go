package connection

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// held is a world whose Stop and start only waited for an earlier client, which
// still holds its lock; the Stop Farol asks by itself is done.
func held(change ...func(*world)) *world {
	answer := capabilityport.ConnectionAnswer{
		Status: Unknown,
		Code:   clientport.TunnelEarlierClient,
		Begun:  7,
	}
	w := &world{
		stop:    answer,
		start:   answer,
		stopped: Done,
		earlier: true,
		again:   capabilityport.ConnectionAnswer{Status: Done},
	}
	for _, one := range change {
		one(w)
	}
	return w
}

// tick passes one supervision period. It returns once it was taken up, which is
// after what the period before did.
func (w *world) tick(t *testing.T) {
	t.Helper()
	select {
	case w.times <- time.Time{}:
	case <-time.After(5 * time.Second):
		t.Fatal("the supervision does not take its timer")
	}
}

// ticks passes n periods.
func (w *world) ticks(t *testing.T, n int) {
	t.Helper()
	for range n {
		w.tick(t)
	}
}

// since is what was asked of the owners after the first from calls.
func (w *world) since(from int) []string { return w.noted()[from:] }

// comes waits until that much was asked since from, and requires exactly want.
func (w *world) comes(t *testing.T, from int, want ...string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); len(w.since(from)) < len(want) && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if got := w.since(from); !slices.Equal(got, want) {
		t.Fatalf("asked %q, want %q", got, want)
	}
}

// stays requires that further periods ask nothing beyond want.
func (w *world) stays(t *testing.T, from int, want ...string) {
	t.Helper()
	w.ticks(t, 3)
	w.comes(t, from, want...)
}

// says waits until the window is told want about the earlier client.
func says(t *testing.T, s *Capability, want connector.EarlierClient) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		seen := watch(t, s, 0).Earlier
		if seen == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("the window is told %q, want %q", seen, want)
		}
	}
}

func stopBy(t *testing.T, s *Capability, by connection.Stopper) *StopResult {
	t.Helper()
	got := s.Stop(context.Background(), StopCommand{By: by})
	return got
}

func TestAStopOverAnEarlierClientIsAskedAgain(t *testing.T) {
	const owners = "stop again owner=true since=7"
	const hold, release = "resume stop", "resume stopped"
	unknown := func(w *world) { w.document = unknownRuntime() }
	for name, one := range map[string]struct {
		by    connection.Stopper
		world *world
		then  []string
	}{
		// The owner's Stop is finished as the owner's own.
		"the owner's":                         {connection.Owner, held(), []string{"lock", "lock", "lock", hold, owners, "record stop", release}},
		"the owner's over an unknown runtime": {connection.Owner, held(unknown), []string{"lock", "lock", "lock", hold, owners, "settle", release}},
	} {
		t.Run(name, func(t *testing.T) {
			w := one.world
			s := serve(t, w)
			if got := stopBy(t, s, one.by); got.Status != Unknown || got.Code != clientport.TunnelEarlierClient {
				t.Fatal(got)
			}
			says(t, s, connector.EarlierClosing)
			from := len(w.noted())
			w.ticks(t, 1)
			w.comes(t, from, "lock")
			w.ticks(t, 1)
			w.comes(t, from, "lock", "lock")
			w.set(func() { w.earlier = false })
			w.ticks(t, 1)
			says(t, s, connector.EarlierClosed)
			// Nothing is owed any more, and nothing was started.
			w.stays(t, from, one.then...)
			if one.by == connection.Owner {
				w.told(t, connector.StopSaved)
			} else {
				w.told(t, 0)
			}
		})
	}
}

// A Stop which found nothing of this process running, but a client that an
// earlier run left, records the owner's wish at once, and is finished as his once
// that client closed. One asked anew for him is his too.
func TestTheOwnersStopOverALeftClientIsRecordedAtOnceAndFinished(t *testing.T) {
	for name, by := range map[string]connection.Stopper{
		"asked":      connection.Owner,
		"asked anew": connection.Renewed,
	} {
		t.Run(name, func(t *testing.T) {
			w := held(func(w *world) { w.left = true })
			s := serve(t, w)
			if got := stopBy(t, s, by); got.Status != Unknown || got.Code != clientport.TunnelEarlierClient || !slices.Contains(w.noted(), "record stop") {
				t.Fatal(got, w.noted())
			}
			says(t, s, connector.EarlierClosing)
			w.set(func() { w.earlier = false })
			from := len(w.noted())
			w.ticks(t, 1)
			says(t, s, connector.EarlierClosed)
			w.stays(t, from, "lock", "resume stop", "stop again owner=true since=7", "record stop", "resume stopped")
		})
	}
}

type waitingStart struct {
	starts
}

func (s waitingStart) Start(ctx context.Context, asked capabilityport.ConnectionStart) capabilityport.ConnectionAnswer {
	answer := s.starts.Start(ctx, asked)
	s.set(func() { s.document = unknownRuntime() })
	return answer
}

// A start and a save-and-connect that only waited leave their runtime unknown:
// the Stop owed for them settles it and records no Stop of the owner.
func TestAStartOverAnEarlierClientOwesOnlyTheSettling(t *testing.T) {
	for name, start := range map[string]func(*Capability){
		"a start": func(s *Capability) { s.Start(context.Background(), StartCommand{}) },
		"a repair": func(s *Capability) {
			s.Start(context.Background(), StartCommand{Repair: true})
		},
		"save and connect": func(s *Capability) {
			s.Connect(context.Background(), windowCommand())
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := held(func(w *world) {
				w.document, w.earlier = unknownRuntime(), false
				if name == "save and connect" {
					w.document = withClient(saved("tunnel"))
					w.key, w.saves = capabilityport.KeyAnswer{Status: Done}, saved("tunnel").With("revision", 3.0)
				}
			})
			s := serve(t, w)
			if name == "save and connect" {
				s.deps.Starts = waitingStart{starts{w}}
			}
			start(s)
			from := len(w.noted())
			w.ticks(t, 1)
			says(t, s, connector.EarlierClosed)
			w.stays(t, from, "lock", "resume stop", "stop again owner=false since=7", "settle", "resume stopped")
		})
	}
}

func TestFarolAsksAboutAnEarlierClientTwentyTimes(t *testing.T) {
	w := held()
	s := serve(t, w)
	stopBy(t, s, connection.Owner)
	from := len(w.noted())
	asked := slices.Repeat([]string{"lock"}, maxAsks)
	w.ticks(t, maxAsks-1)
	w.comes(t, from, asked[1:]...)
	says(t, s, connector.EarlierClosing)
	w.ticks(t, 1)
	says(t, s, connector.EarlierOpen)
	// No more is asked, even once it closed.
	w.set(func() { w.earlier = false })
	w.stays(t, from, asked...)
	says(t, s, connector.EarlierOpen)
}

func TestACommandOfTheOwnerCancelsWhatWasOwed(t *testing.T) {
	done := capabilityport.ConnectionAnswer{Status: Done}
	for name, one := range map[string]struct {
		command func(*testing.T, *world, *Capability)
		then    connector.EarlierClient
	}{
		"a start": {func(t *testing.T, w *world, s *Capability) {
			w.set(func() { w.start = done })
			s.Start(context.Background(), StartCommand{})
		}, ""},
		"a change of the authority": {func(t *testing.T, _ *world, s *Capability) {
			s.Commanded(context.Background(), false)
		}, ""},
		"a Stop that fails otherwise": {func(t *testing.T, w *world, s *Capability) {
			w.set(func() {
				w.stop = capabilityport.ConnectionAnswer{
					Status: Unknown,
					Code:   "U",
				}
			})
			stopBy(t, s, connection.Owner)
		}, ""},
		"Quit": {func(t *testing.T, _ *world, s *Capability) { stopBy(t, s, connection.Quit) }, ""},
		// The next Stop found it closed: nothing is owed, and it is said.
		"a Stop that is done": {func(t *testing.T, w *world, s *Capability) {
			w.set(func() { w.stop = done })
			stopBy(t, s, connection.Owner)
		}, connector.EarlierClosed},
		// Also after one in between that failed otherwise.
		"a Stop that is done later": {func(t *testing.T, w *world, s *Capability) {
			w.set(func() {
				w.stop = capabilityport.ConnectionAnswer{
					Status: Unknown,
					Code:   "U",
				}
			})
			stopBy(t, s, connection.Owner)
			w.set(func() { w.stop = done })
			stopBy(t, s, connection.Owner)
		}, connector.EarlierClosed},
	} {
		t.Run(name, func(t *testing.T) {
			w := held()
			s := serve(t, w)
			stopBy(t, s, connection.Owner)
			one.command(t, w, s)
			says(t, s, one.then)
			w.set(func() { w.earlier = false })
			w.stays(t, len(w.noted()))
		})
	}
}

// A start begun after the answer is what the start owner refuses the second Stop
// for: nothing is recorded and nothing more is asked.
func TestAStartBegunSinceEndsWhatWasOwed(t *testing.T) {
	w := held(func(w *world) {
		w.earlier, w.again = false, capabilityport.ConnectionAnswer{
			Status: Refused,
			Code:   string(domain.ErrConnectorAuthority),
		}
	})
	s := serve(t, w)
	stopBy(t, s, connection.Owner)
	from := len(w.noted())
	w.ticks(t, 1)
	says(t, s, "")
	w.stays(t, from, "lock", "resume stop", "stop again owner=true since=7", "resume stopped")
}

// Where the client holds the lock again as the Stop asks it, the question stays.
func TestAnEarlierClientThatIsBackIsAskedAboutFurther(t *testing.T) {
	w := held(func(w *world) {
		w.earlier = false
		w.again = w.stop
	})
	s := serve(t, w)
	stopBy(t, s, connection.Owner)
	from := len(w.noted())
	once := []string{"lock", "resume stop", "stop again owner=true since=7", "resume stopped"}
	w.ticks(t, 1)
	w.comes(t, from, once...)
	w.ticks(t, 1)
	w.comes(t, from, append(once, once...)...)
	says(t, s, connector.EarlierClosing)
}

// Where no answer ever waited, a done Stop says nothing of an earlier client.
func TestAPlainStopSaysNothingOfAnEarlierClient(t *testing.T) {
	w := held(func(w *world) { w.stop = capabilityport.ConnectionAnswer{Status: Done} })
	s := serve(t, w)
	stopBy(t, s, connection.Owner)
	says(t, s, "")
}

// A repair that waited for the client while the owner's Stop ran: the Stop that
// is then done says that the client closed.
func TestARepairThatAnsweredDuringAStopIsToldClosed(t *testing.T) {
	w := held(func(w *world) {
		w.stop, w.starting, w.late = capabilityport.ConnectionAnswer{Status: Done}, make(chan struct{}), &w.start
		w.halting, w.halted = make(chan struct{}), make(chan struct{})
	})
	s := serve(t, w)
	repaired, stopped := make(chan connection.Outcome, 1), make(chan struct{})
	go func() {
		got := s.Start(context.Background(), StartCommand{Repair: true})
		repaired <- got
	}()
	<-w.starting
	go func() {
		defer close(stopped)
		s.Stop(context.Background(), StopCommand{By: connection.Owner})
	}()
	<-w.halting
	// The lower start has answered. The public result waits for this halt.
	for end := time.Now().Add(5 * time.Second); !slices.Contains(w.noted(), "answered"); {
		if time.Now().After(end) {
			close(w.halted)
			t.Fatal(w.noted())
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case got := <-repaired:
		close(w.halted)
		t.Fatal("answered before halt", got)
	default:
	}
	close(w.halted)
	<-stopped
	if got := <-repaired; got.Status != Refused || got.Code != "CONNECTOR_START_FAILED" {
		t.Fatal(got)
	}
	says(t, s, connector.EarlierClosed)
	w.stays(t, len(w.noted()))
}

// An attempt under way at the question may yet do nothing: the Stop stays owed.
func TestAnAttemptUnderWayKeepsTheStopOwed(t *testing.T) {
	w := held(func(w *world) {
		w.earlier, w.again = false, capabilityport.ConnectionAnswer{
			Status: Refused,
			Code:   string(domain.ErrConnectorRunning),
		}
	})
	s := serve(t, w)
	stopBy(t, s, connection.Owner)
	from := len(w.noted())
	once := []string{"lock", "resume stop", "stop again owner=true since=7", "resume stopped"}
	w.ticks(t, 2)
	w.comes(t, from, append(once, once...)...)
	says(t, s, connector.EarlierClosing)
}

// No run of Farol's own starts between the owed Stop's halt and its record.
func TestNoResumeRunsBesideTheOwedStop(t *testing.T) {
	w := held()
	w.recording = func() {
		w.mu.Lock()
		free := !w.resumeHeld
		w.mu.Unlock()
		if free {
			w.note("resume starts")
		}
	}
	s := serve(t, w)
	stopBy(t, s, connection.Owner)
	w.set(func() { w.earlier = false })
	from := len(w.noted())
	w.ticks(t, 1)
	says(t, s, connector.EarlierClosed)
	w.stays(t, from, "lock", "resume stop", "stop again owner=true since=7", "record stop", "resume stopped")
}

// A start of Farol's own that met the client, at the launch or later, is owed
// the same settling as the owner's.
func TestAStartOfFarolsOwnThatMetAnEarlierClientIsSettled(t *testing.T) {
	settled := []string{"lock", "resume stop", "stop again owner=false since=7", "settle", "resume stopped"}
	beside := func() (*world, *Capability) {
		w := held(func(w *world) { w.document, w.earlier, w.run = unknownRuntime(), false, "unknown" })
		return w, serve(t, w)
	}
	w, s := beside()
	w.set(func() { w.waited = 7 })
	if _, err := s.Launch(context.Background(), LaunchCommand{}); err != nil {
		t.Fatal(err)
	}
	says(t, s, connector.EarlierClosing)
	from := len(w.noted())
	w.ticks(t, 1)
	says(t, s, connector.EarlierClosed)
	w.stays(t, from, settled...)

	// A later run of the resume answers nobody: the next period takes it up.
	w, s = beside()
	w.set(func() { w.waited = 7 })
	from = len(w.noted())
	w.ticks(t, 1)
	says(t, s, connector.EarlierClosed)
	w.stays(t, from, settled...)

	// A command of the owner after it speaks for itself.
	w, s = beside()
	w.set(func() { w.waited, w.stop = 7, capabilityport.ConnectionAnswer{Status: Done} })
	stopBy(t, s, connection.Owner)
	w.stays(t, len(w.noted()))
}

// A recovery that met the client is taken up with its check, and is owed the
// same settling.
func TestARecoveryThatMetAnEarlierClientIsSettled(t *testing.T) {
	w := held(func(w *world) { w.document, w.earlier = unknownRuntime(), false })
	s := serve(t, w)
	w.set(func() { w.waited = 7 })
	s.Signal(context.Background(), network)
	w.reports <- nil
	says(t, s, connector.EarlierClosing)
	from := len(w.noted())
	w.ticks(t, 1)
	says(t, s, connector.EarlierClosed)
	w.stays(t, from, "lock", "resume stop", "stop again owner=false since=7", "settle", "resume stopped")
}

// connectiondomain.Quit records the owner's Stop that is still owed where its own halt is
// confirmed: the client is gone by then. Otherwise it records nothing.
func TestAQuitRecordsTheOwnersStopItStillOwes(t *testing.T) {
	done := capabilityport.ConnectionAnswer{Status: Done}
	waits := capabilityport.ConnectionAnswer{
		Status: Unknown,
		Code:   clientport.TunnelEarlierClient,
		Begun:  7,
	}
	for name, one := range map[string]struct {
		by      connection.Stopper
		quit    capabilityport.ConnectionAnswer
		records bool
	}{
		"the owner's, closed by then": {connection.Owner, done, true},
		"the owner's, still held":     {connection.Owner, waits, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := held(func(w *world) { w.document = unknownRuntime() })
			s := serve(t, w)
			stopBy(t, s, one.by)
			w.set(func() { w.stop = one.quit })
			from := len(w.noted())
			stopBy(t, s, connection.Quit)
			asked := w.since(from)
			if slices.Contains(asked, "settle") != one.records {
				t.Fatal(asked)
			}
		})
	}
}

// An owed Stop of the owner whose record fails is owed no longer, and the resume
// is told that the settings do not have it.
func TestAnOwedStopThatIsNotSavedIsToldToTheResume(t *testing.T) {
	w := held()
	s := serve(t, w)
	stopBy(t, s, connection.Owner)
	w.told(t, connector.StopUnsaved)
	w.set(func() { w.earlier, w.stopped, w.record = false, Refused, 0 })
	from := len(w.noted())
	w.ticks(t, 1)
	w.comes(t, from, "lock", "resume stop", "stop again owner=true since=7", "record stop", "resume stopped")
	w.told(t, connector.StopUnsaved)
}
