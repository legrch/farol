package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
)

func TestAStartTakesTheConnectorOverAndIsRefusedWhileClosed(t *testing.T) {
	ctx := context.Background()
	w := &world{closed: true, start: capability.ConnectionAnswer{Status: Done, Evidence: &capability.ConnectionEvidence{BuildID: "b"}}}
	s := serve(t, w)
	if got, err := s.Start(ctx, StartCommand{}); err != nil || got.Status != Refused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal(got, err)
	}
	expect(t, w)
	w.set(func() { w.closed = false })
	if got, err := s.Start(ctx, StartCommand{Repair: true}); err != nil || got.Status != Done || got.Evidence.BuildID != "b" {
		t.Fatal(got, err)
	}
	expect(t, w, "supersede", "changing", "repair", "answered")
}

func TestSavingAndConnectingEndsAtTheFirstStepThatIsNotDone(t *testing.T) {
	for name, row := range map[string]struct {
		change func(*world)
		status Status
		step   Step
		code   string
		calls  []string
	}{
		"closed": {func(w *world) { w.closed = true }, Refused, KeyAdmission, "AUTHORITY_CHANGE_IN_PROGRESS", nil},
		"held":   {func(w *world) { w.taken = true }, Refused, KeyAdmission, "AUTHORITY_CHANGE_IN_PROGRESS", []string{"reserve"}},
		"key lost": {func(w *world) {
			w.key = capability.KeyAnswer{Status: Unknown, Code: "K", Recovery: &capability.KeyRecovery{}}
		}, Unknown, KeySaved, "K",
			[]string{"reserve", "supersede", "changing", "key a", "release", "answered"}},
		"not shown": {func(w *world) { w.saves = saved("b") }, Unknown, KeySaved, codeStep,
			[]string{"reserve", "supersede", "changing", "key a", "release", "answered"}},
		"another computer": {func(w *world) { w.saves = saved("a").With("computer.generation", 9.0) }, Refused, ConnectAdmission,
			"AUTHORITY_CHANGE_IN_PROGRESS", []string{"reserve", "supersede", "changing", "key a", "release", "answered"}},
		"start lost": {func(w *world) { w.start = capability.ConnectionAnswer{Status: Unknown, Code: "S"} }, Unknown, Connecting, "S",
			[]string{"reserve", "supersede", "changing", "key a", "start held", "release", "answered"}},
		"connected": {func(*world) {}, Done, Connected, "",
			[]string{"reserve", "supersede", "changing", "key a", "start held", "release", "answered"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{key: capability.KeyAnswer{Status: Done}, start: capability.ConnectionAnswer{Status: Done}, saves: saved("a")}
			row.change(w)
			s := serve(t, w)
			got, err := s.Connect(context.Background(), ConnectCommand{TunnelID: "a"})
			if err != nil || got.Status != row.status || got.Step != row.step || got.Code != row.code {
				t.Fatal(got, err)
			}
			expect(t, w, row.calls...)
		})
	}
}

func TestAStopWithdrawsTheStartOfASaveAndConnect(t *testing.T) {
	ctx := context.Background()
	w := &world{key: capability.KeyAnswer{Status: Done}, saves: saved("a"), starting: make(chan struct{}),
		stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
	s := serve(t, w)
	ended := make(chan *ConnectResult, 1)
	go func() {
		got, _ := s.Connect(ctx, ConnectCommand{TunnelID: "a"})
		ended <- got
	}()
	<-w.starting
	// One at a time: a second is refused beside it.
	if second, err := s.Connect(ctx, ConnectCommand{TunnelID: "b"}); err != nil || second.Status != Refused || second.Code != "CONNECTOR_ALREADY_RUNNING" {
		t.Fatal(second, err)
	}
	if _, err := s.Stop(ctx, StopCommand{By: Owner}); err != nil {
		t.Fatal(err)
	}
	if got := <-ended; got.Status != Refused || got.Step != Connecting || got.Code != "WITHDRAWN" {
		t.Fatal(got)
	}
}

// Until a Stop has ended, a click on Start is refused as saving and connecting
// is, and no check begins that could spend a challenge.
func TestNothingBeginsWhileAStopIsUnderWay(t *testing.T) {
	ctx := context.Background()
	w := &world{stop: capability.ConnectionAnswer{Status: Done}, stopped: Done, start: capability.ConnectionAnswer{Status: Done},
		halting: make(chan struct{}), halted: make(chan struct{})}
	s := serve(t, w)
	ended := make(chan *StopResult, 1)
	go func() {
		got, _ := s.Stop(ctx, StopCommand{By: Owner})
		ended <- got
	}()
	<-w.halting
	for _, repair := range []bool{false, true} {
		if got, err := s.Start(ctx, StartCommand{Repair: repair}); err != nil || got.Status != Refused || got.Code != "CONNECTOR_ALREADY_RUNNING" {
			t.Fatal(got, err)
		}
	}
	w.set(func() {
		if w.withheld != 1 {
			t.Error("a check may begin", w.withheld)
		}
	})
	close(w.halted)
	if got := <-ended; got.Status != Done {
		t.Fatal(got)
	}
	expect(t, w, "resume stop", "stopping", "stop owner", "record stop", "receipt", "resume stopped")
	w.set(func() {
		if w.withheld != 0 {
			t.Error("still withheld", w.withheld)
		}
	})
	if got, err := s.Start(ctx, StartCommand{}); err != nil || got.Status != Done {
		t.Fatal(got, err)
	}
}

// A Stop finds the start of the owner's own click, however far it got.
// A start of the owner that is done is his newer answer, and removes the mark.
// Any other leaves it, and so does a start that a Stop came beside.
func TestOnlyADoneStartOfTheOwnerRemovesAnEarlierMark(t *testing.T) {
	ctx := context.Background()
	for status, stands := range map[Status]bool{Done: false, Refused: true, Unknown: true} {
		w := &world{start: capability.ConnectionAnswer{Status: status}, standing: true}
		if _, err := serve(t, w).Start(ctx, StartCommand{}); err != nil || w.stands() != stands {
			t.Fatal(status, err, w.stands())
		}
	}
	w := &world{start: capability.ConnectionAnswer{Status: Done}, stop: capability.ConnectionAnswer{Status: Unknown}}
	s := serve(t, w)
	w.started = func() {
		if _, err := s.Stop(ctx, StopCommand{By: Owner}); err != nil {
			t.Error(err)
		}
	}
	if _, err := s.Start(ctx, StartCommand{}); err != nil || !w.stands() {
		t.Fatal("the start removed the mark of a later Stop", err)
	}
}

func TestAStopWithdrawsAStart(t *testing.T) {
	ctx := context.Background()
	w := &world{starting: make(chan struct{}), stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
	s := serve(t, w)
	ended := make(chan *StartResult, 1)
	go func() {
		got, _ := s.Start(ctx, StartCommand{})
		ended <- got
	}()
	<-w.starting
	if _, err := s.Stop(ctx, StopCommand{By: Owner}); err != nil {
		t.Fatal(err)
	}
	if got := <-ended; got.Status != Refused || got.Code != "WITHDRAWN" {
		t.Fatal(got)
	}
}
