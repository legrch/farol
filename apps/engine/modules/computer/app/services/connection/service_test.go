package connection

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// world is every owner around the connection, in memory. It notes each effect in
// the order it was asked for.
type world struct {
	mu    sync.Mutex
	calls []string

	closed bool
	// configuring: a command of the window is being served.
	configuring bool
	state       connector.Process
	busy        bool
	taken       bool
	// restoring: Farol is giving the saved connection back by itself.
	restoring bool
	// viewing, where set, runs while a look asks what is being given back.
	viewing func()
	// earlier says that an earlier client still holds its lock; again is the
	// answer to the Stop Farol asks by itself.
	earlier  bool
	again    capability.ConnectionAnswer
	document *document.Object
	// saves is the document a done key change leaves.
	saves *document.Object

	start, stop capability.ConnectionAnswer
	// left says of stop that only the client of an earlier run is not confirmed.
	left     bool
	key      capability.KeyAnswer
	stopped  connector.RecordStatus
	unsaved  string
	receipts error
	// starting, where set, is entered by a start, which then waits for its end.
	starting chan struct{}
	// waited is the Begun of a start of Farol's own that met that client, until
	// it is taken.
	waited uint64
	// late, where set, is what a start that waits in starting answers.
	late *capability.ConnectionAnswer
	// lateAfter, where set, is what that answer waits for.
	lateAfter chan struct{}
	// recording, where set, runs while a stop is recorded; resumeHeld says that
	// Farol's own resume is held back then.
	recording  func()
	resumeHeld bool
	// record is what the resume was last told of the owner's Stop.
	record connector.StopRecord
	// keeps is why the resume gives nothing back to the folder flow.
	keeps connector.Refusal
	// halting, where set, is entered by a Stop's halt, which then waits for halted.
	halting, halted chan struct{}
	// haltTaken says that a Stop has taken the two.
	haltTaken bool
	// withheld counts the Stops that let no check begin.
	withheld int
	// commands still run after the Stop of an update; quitting says for whom, and
	// waits is how long they are waited for.
	commands, quitting bool
	waits              time.Duration
	run                string
	// folders is what a launch finds of the approved folders, and looking, where
	// set, runs while they are looked at.
	folders connector.LaunchWithdrawal
	looking func()
	// asked is what the resume was asked for last.
	asked   capability.ConnectionLaunch
	reports chan []connectiondomain.Report
	times   chan time.Time
}

func (w *world) note(call string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls = append(w.calls, call)
}

func (w *world) noted() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.calls)
}

func (w *world) set(change func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change()
}

func (w *world) Closed() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.closed }

func (w *world) Quitting() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.quitting }

// commandsEnded notes how long the Stop of an update waits at most.
func (w *world) commandsEnded(_ context.Context, within time.Duration) bool {
	w.note("commands")
	w.mu.Lock()
	defer w.mu.Unlock()
	w.waits = within
	return !w.commands
}

func (w *world) Configuring() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.configuring }

func (w *world) Current(context.Context) *document.Object {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.document
}

func (w *world) Stopped(_ context.Context, stop connector.Stop, _ time.Time) connector.Recorded {
	w.note("record " + string(stop.Purpose))
	if w.recording != nil {
		w.recording()
	}
	return connector.Recorded{Status: w.stopped, Code: w.unsaved, Document: w.document}
}

func (w *world) Settled(context.Context) connector.Recorded {
	w.note("settle")
	return connector.Recorded{Status: w.stopped, Code: w.unsaved, Document: w.document}
}

// Stop is the slot's.
func (w *world) Stop() func() {
	w.set(func() { w.withheld++ })
	return func() { w.set(func() { w.withheld-- }) }
}

func (w *world) Clear(context.Context) error { w.note("receipt"); return w.receipts }

func (w *world) ReserveKeyChange(context.Context) (func(), connector.Recorded) {
	w.note("reserve")
	if w.taken {
		return nil, connector.Recorded{Status: connector.RecordRefused, Code: "AUTHORITY_CHANGE_IN_PROGRESS"}
	}
	return func() { w.note("release") }, connector.Recorded{}
}

func (w *world) Configure(_ context.Context, change capability.KeyChange) capability.KeyAnswer {
	w.note("key " + change.TunnelID)
	if w.key.Status == connector.RecordDone {
		w.set(func() { w.document = w.saves })
	}
	return w.key
}

// Withdraw is the withdrawal of the folders at a launch.
func (w *world) Withdraw(context.Context) connector.LaunchWithdrawal {
	w.note("folders")
	if w.looking != nil {
		w.looking()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.folders
}

// fine are folders that hold no start back.
func fine() connector.LaunchWithdrawal {
	return connector.LaunchWithdrawal{Status: Done, Settled: true, Withdrawn: true}
}

type starts struct{ *world }

func (s starts) State() connector.Process { s.mu.Lock(); defer s.mu.Unlock(); return s.state }

func (s starts) Start(ctx context.Context, asked capability.ConnectionStart) capability.ConnectionAnswer {
	switch {
	case asked.Change:
		s.note("start change")
	case asked.Held:
		s.note("start held")
	case asked.Repair:
		s.note("repair")
	default:
		s.note("start")
	}
	if s.starting != nil {
		close(s.starting)
		<-ctx.Done()
		if s.lateAfter != nil {
			<-s.lateAfter
		}
		if s.late != nil {
			return *s.late
		}
		return capability.ConnectionAnswer{Status: connector.RecordRefused, Code: "WITHDRAWN"}
	}
	return s.world.start
}

func (s starts) Stop(_ context.Context, asked capability.ConnectionStop) capability.ConnectionStopped {
	if asked.Since != nil {
		s.note(fmt.Sprintf("stop again owner=%v since=%d", asked.Owner, *asked.Since))
		s.mu.Lock()
		defer s.mu.Unlock()
		return capability.ConnectionStopped{ConnectionAnswer: s.world.again}
	}
	switch asked {
	case capability.ConnectionStop{Owner: true}:
		s.note("stop owner")
	case capability.ConnectionStop{Owner: true, Renewed: true}:
		s.note("stop renewed")
	case capability.ConnectionStop{Owner: true, Change: true}:
		s.note("stop change")
	case capability.ConnectionStop{Update: true}:
		s.note("stop update")
	default:
		s.note("stop")
	}
	s.mu.Lock()
	waits := s.halting != nil && !s.haltTaken
	s.haltTaken = true
	s.mu.Unlock()
	// Only the first of two Stops waits.
	if waits {
		close(s.halting)
		<-s.halted
	}
	return capability.ConnectionStopped{ConnectionAnswer: s.stop, Left: s.left}
}

func (s starts) Observe(ctx context.Context) []connectiondomain.Report {
	select {
	case reports := <-s.reports:
		return reports
	case <-ctx.Done():
		return nil
	}
}

func (s starts) Signal(_ context.Context, event capability.ConnectionEvent) {
	s.note([]string{"", "suspended", "resumed", "changing", "stopping", "closed", "abandoned"}[event])
}

func (s starts) Inherit(restarts connector.Restarts, successor bool) {
	if successor || restarts != (connector.Restarts{}) {
		s.note("inherit")
	}
}

func (s starts) Launched() { s.note("launched") }

func (s starts) Waited() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	begun := s.waited
	s.world.waited = 0
	return begun
}

type resumes struct{ *world }

func (r resumes) Launch(_ context.Context, asked capability.ConnectionLaunch) (string, error) {
	r.note("launch")
	r.set(func() { r.asked = asked })
	return r.run, nil
}

func (r resumes) CalledOff(_ context.Context, drain capability.ConnectionDrain) (string, error) {
	if !drain.WasRunning || drain.Before == nil || drain.Stopped == nil {
		return "", errors.New("the drain is not whole")
	}
	r.note("called off")
	return r.run, nil
}
func (r resumes) Answered()  { r.note("answered") }
func (r resumes) Supersede() { r.note("supersede") }

// Started keeps the hold as the resume does.
func (r resumes) Started(ctx context.Context) {
	r.note("started")
	r.set(func() {
		if ctx.Err() == nil {
			r.record = 0
		}
	})
}

func (r resumes) Ended(live bool) {
	if live {
		r.note("ended")
	}
}
func (r resumes) GivesBack() connector.Refusal { r.note("gives back"); return r.keeps }

func (r resumes) Stop(context.Context) error {
	r.note("resume stop")
	r.set(func() { r.resumeHeld = true })
	return nil
}
func (r resumes) Stopped(record connector.StopRecord) {
	r.note("resume stopped")
	r.set(func() { r.resumeHeld, r.record = false, record })
}
func (r resumes) Suspend() { r.note("suspend") }
func (r resumes) Wake()    { r.note("wake") }
func (r resumes) View(context.Context) (connector.FolderCheck, bool) {
	r.mu.Lock()
	viewing := r.viewing
	r.mu.Unlock()
	if viewing != nil {
		viewing()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return "", r.restoring
}
func (r resumes) Close(context.Context) error { r.note("resume close"); return nil }

func (w *world) Timer(time.Duration) (<-chan time.Time, func() bool) {
	return nil, func() bool { return true }
}
func (w *world) Ticker(time.Duration) (<-chan time.Time, func()) { return w.times, func() {} }

// first is the document of a first run.
func first() *document.Object {
	d, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		panic(err)
	}
	return d
}

// saved is a document with that tunnel chosen and its key saved.
func saved(tunnel string) *document.Object {
	return first().
		With("connectors.secureMcp.tunnelId", tunnel).With("connectors.secureMcp.credential", "stored")
}

func serve(t *testing.T, w *world) *Service {
	t.Helper()
	if w.document == nil {
		w.document = first()
	}
	w.reports = make(chan []connectiondomain.Report)
	w.times = make(chan time.Time)
	names := 0
	s := New(Dependencies{Records: w, Starts: starts{w}, Resume: resumes{w}, Keys: w, Reservation: w, Slot: w, Folders: w,
		Taken: func() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.taken },
		Busy:  func() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.busy },
		Earlier: func() bool {
			w.note("lock")
			w.mu.Lock()
			defer w.mu.Unlock()
			return w.earlier
		},
		CommandsEnded: w.commandsEnded,
		Receipts:      w, Desktop: w, Timers: w, BuildID: "build", Now: func() time.Time { return time.Unix(0, 0) },
		NewID: func() string { names++; return "drain-" + string(rune('0'+names)) }})
	t.Cleanup(func() {
		if _, err := s.Close(context.Background(), CloseCommand{}); err != nil {
			t.Error(err)
		}
	})
	return s
}

func expect(t *testing.T, w *world, calls ...string) {
	t.Helper()
	if got := w.noted(); !slices.Equal(got, calls) {
		t.Fatalf("asked %q, want %q", got, calls)
	}
}

func TestADesktopThatIsGoneIsToldToTheStarts(t *testing.T) {
	w := &world{}
	s := serve(t, w)
	if _, err := s.Abandon(context.Background(), AbandonCommand{}); err != nil {
		t.Fatal(err)
	}
	expect(t, w, "abandoned")
}

func TestACloseJoinsTheChecksAndEndsTheWaits(t *testing.T) {
	w := &world{}
	s := serve(t, w)
	if _, err := s.Signal(context.Background(), SignalCommand{Event: Sample}); err != nil {
		t.Fatal(err)
	}
	shown, err := s.Watch(context.Background(), WatchQuery{})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		_, err := s.Watch(context.Background(), WatchQuery{After: shown.Sequence + 100})
		ended <- err
	}()
	if _, err := s.Close(context.Background(), CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	expect(t, w, "closed", "resume close")
	// Nothing is checked any more, and nothing is saved and connected.
	s.check()
	refused, err := s.Connect(context.Background(), ConnectCommand{TunnelID: "a"})
	if err != nil || refused.Status != Refused || refused.Step != KeyAdmission {
		t.Fatal(refused, err)
	}
}
