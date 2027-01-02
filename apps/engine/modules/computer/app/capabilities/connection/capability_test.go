package connection

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/tests/support/changes"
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
	again    capabilityport.ConnectionAnswer
	document *document.Object
	// saves is the document a done key change leaves.
	saves *document.Object

	start capabilityport.ConnectionAnswer
	stop  capabilityport.ConnectionAnswer
	// left says of stop that only the client of an earlier run is not confirmed.
	left    bool
	key     capabilityport.KeyAnswer
	stopped connector.RecordStatus
	unsaved string
	// starting, where set, is entered by a start, which then waits for its end.
	starting chan struct{}
	// waited is the Begun of a start of Farol's own that met that client, until
	// it is taken.
	waited uint64
	// late, where set, is what a start that waits in starting answers.
	late *capabilityport.ConnectionAnswer
	// lateAfter, where set, is what that answer waits for.
	lateAfter chan struct{}
	// recording, where set, runs while a stop is recorded; resumeHeld says that
	// Farol's own resume is held back then.
	recording  func()
	resumeHeld bool
	// record is what the resume was last told of the owner's Stop.
	record connector.StopRecord
	// keeps is why the resume gives nothing back to the folder flow.
	keeps domain.ConnectorRefusal
	// halting, where set, is entered by a Stop's halt, which then waits for halted.
	halting chan struct{}
	halted  chan struct{}
	// haltTaken says that a Stop has taken the two.
	haltTaken bool
	// withheld counts the Stops that let no check begin.
	withheld int
	run      string
	// folders is what a launch finds of the approved folders, and looking, where
	// set, runs while they are looked at.
	folders connector.LaunchWithdrawal
	looking func()
	// asked is what the resume was asked for last.
	asked   capabilityport.ConnectionLaunch
	reports chan []connection.Report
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

func (w *world) Facts() host.Facts {
	w.mu.Lock()
	defer w.mu.Unlock()
	return host.Facts{
		Closed:      w.closed,
		Configuring: w.configuring,
	}
}

func (w *world) Current(context.Context) *document.Object {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.document
}

// Record notes a stop by what it is for.
func (w *world) Record(_ context.Context, change request.Change) connector.Recorded {
	if change.Kind != "publishStop" {
		w.note(change.Kind)
	} else {
		w.note("record " + string(w.purpose(change)))
	}
	if w.recording != nil {
		w.recording()
	}
	return connector.Recorded{
		Status:   w.stopped,
		Code:     w.unsaved,
		Document: w.document,
	}
}

// purpose is what a stop is for, as it shows over a ready runtime: only a drain
// for verification keeps one.
func (w *world) purpose(change request.Change) connector.StopPurpose {
	next, err := changes.Over(change, runs("ready").With("revision", w.Current(context.Background()).Get("revision")))
	switch {
	case err != nil:
		return ""
	case next.Get("connectors.secureMcp.runtime") == nil:
		return connector.StopRequested
	}
	return connector.StopForVerification
}

func (w *world) Settle(context.Context) connector.Recorded {
	w.note("settle")
	return connector.Recorded{
		Status:   w.stopped,
		Code:     w.unsaved,
		Document: w.document,
	}
}

// Stop is the slot's.
func (w *world) Stop() func() {
	w.set(func() { w.withheld++ })
	return func() { w.set(func() { w.withheld-- }) }
}

func (w *world) ReserveKeyChange(context.Context) *capabilityport.ReserveKeyChangeResult {
	w.note("reserve")
	if w.taken {
		return &capabilityport.ReserveKeyChangeResult{
			Recorded: connector.Recorded{
				Status: connector.RecordRefused,
				Code:   "AUTHORITY_CHANGE_IN_PROGRESS",
			},
		}
	}
	return &capabilityport.ReserveKeyChangeResult{
		Release: func() { w.note("release") },
	}
}

func (w *world) Configure(_ context.Context, change capabilityport.KeyChange) capabilityport.KeyAnswer {
	w.note("key " + change.TunnelID)
	if w.key.Status == connector.RecordDone {
		w.set(func() { w.document = w.saves })
	}
	answer := w.key
	if answer.Document == nil {
		answer.Document = w.saves
	}
	return answer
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
	return connector.LaunchWithdrawal{
		Status:    Done,
		Settled:   true,
		Withdrawn: true,
	}
}

type starts struct {
	*world
}

func (s starts) State() connector.Process { s.mu.Lock(); defer s.mu.Unlock(); return s.state }

func (s starts) Start(ctx context.Context, asked capabilityport.ConnectionStart) capabilityport.ConnectionAnswer {
	switch {
	case asked.Change:
		s.note("start change")
	case asked.Held && asked.Repair:
		s.note("repair held")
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
		return capabilityport.ConnectionAnswer{
			Status: connector.RecordRefused,
			Code:   "WITHDRAWN",
		}
	}
	return s.world.start
}

func (s starts) Stop(_ context.Context, asked capabilityport.ConnectionStop) capabilityport.ConnectionStopped {
	if asked.Since != nil {
		s.note(fmt.Sprintf("stop again owner=%v since=%d", asked.Owner, *asked.Since))
		s.mu.Lock()
		defer s.mu.Unlock()
		return capabilityport.ConnectionStopped{ConnectionAnswer: s.world.again}
	}
	switch asked {
	case capabilityport.ConnectionStop{Owner: true}:
		s.note("stop owner")
	case capabilityport.ConnectionStop{
		Owner:   true,
		Renewed: true,
	}:
		s.note("stop renewed")
	case capabilityport.ConnectionStop{
		Owner:  true,
		Change: true,
	}:
		s.note("stop change")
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
	return capabilityport.ConnectionStopped{
		ConnectionAnswer: s.stop,
		Left:             s.left,
	}
}

func (s starts) Observe(ctx context.Context) []connection.Report {
	select {
	case reports := <-s.reports:
		return reports
	case <-ctx.Done():
		return nil
	}
}

func (s starts) Inherit(params capabilityport.InheritParams) {
	restarts := params.Restarts
	successor := params.Successor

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

type resumes struct {
	*world
}

func (r resumes) Launch(_ context.Context, asked capabilityport.ConnectionLaunch) (string, error) {
	r.note("launch")
	r.set(func() { r.asked = asked })
	return r.run, nil
}

func (r resumes) Answered() { r.note("answered") }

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

func (r resumes) GivesBack() domain.ConnectorRefusal { r.note("gives back"); return r.keeps }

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

func (r resumes) Wake() { r.note("wake") }

func (r resumes) View(context.Context) *capabilityport.ViewResult {
	r.mu.Lock()
	viewing := r.viewing
	r.mu.Unlock()
	if viewing != nil {
		viewing()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return &capabilityport.ViewResult{
		Restoring: r.restoring,
	}
}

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

func serve(t *testing.T, w *world) *Capability {
	t.Helper()
	return serveWithResume(t, w, resumes{w})
}

func serveWithResume(t *testing.T, w *world, owner capabilityport.ConnectionResume) *Capability {
	t.Helper()
	if w.document == nil {
		w.document = first()
	}
	w.reports = make(chan []connection.Report)
	w.times = make(chan time.Time)
	s := New(Deps{
		Records:     w,
		Starts:      starts{w},
		Resume:      owner,
		Keys:        w,
		Reservation: w,
		Slot:        w,
		Folders:     w,
		Earlier:     w,
		Desktop:     w,
		Timers:      w,
		BuildID:     "build",
		Now:         func() time.Time { return time.Unix(0, 0) },
	})
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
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

// runs is a document whose saved runtime is in that state.
func runs(state string) *document.Object {
	d := saved("tunnel")
	return d.With("connectors.secureMcp.runtime", document.New(
		document.Pair{
			Key:   "state",
			Value: state,
		},
		document.Pair{
			Key:   "runtimeGeneration",
			Value: "run",
		},
		document.Pair{
			Key:   "connectorGeneration",
			Value: d.Get("connectors.secureMcp.generation"),
		},
		document.Pair{
			Key:   "computerGeneration",
			Value: d.Get("computer.generation"),
		},
		document.Pair{
			Key:   "buildId",
			Value: "build",
		},
		document.Pair{
			Key:   "observedAt",
			Value: "2026-01-01T00:00:00.000Z",
		},
	))
}

// unreadable is a document the connector rules cannot read.
func unreadable() *document.Object {
	return saved("tunnel").With("connectors.secureMcp.generation", "none")
}

func (s *Capability) begunChecks() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checks
}

func (noRecords) Current(context.Context) *document.Object { return nil }

// until waits for that many checks under way.
func until(t *testing.T, s *Capability, want int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); s.begunChecks() != want; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(s.begunChecks())
		}
	}
}

func TestGuideKeepsUnclassifiedConnectionAnswersUnknown(t *testing.T) {
	if got := guideAnswer(connection.Outcome{}); got.Status != "unknown" {
		t.Fatal(got)
	}
}

func (w *world) Changing() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.taken
}

func (w *world) Busy() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.busy
}

func (w *world) Earlier() bool {
	w.note("lock")
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.earlier
}
