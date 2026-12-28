package connection

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestAStartTakesTheConnectorOverAndIsRefusedWhileClosed(t *testing.T) {
	ctx := context.Background()
	w := &world{closed: true, start: capability.ConnectionAnswer{Status: Done, Evidence: &connectiondomain.Evidence{BuildID: "b"}}}
	s := serve(t, w)
	if got, err := s.Start(ctx, StartCommand{}); err != nil || got.Status != Refused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal(got, err)
	}
	expect(t, w)
	w.set(func() { w.closed = false })
	if got, err := s.Start(ctx, StartCommand{Repair: true}); err != nil || got.Status != Done || got.Evidence.BuildID != "b" {
		t.Fatal(got, err)
	}
	expect(t, w, "supersede", "changing", "repair", "started", "answered")
}

// The first start of a host without a window comes after the folders, and where
// they are not settled nothing is taken over and their own code is the answer.
func TestAFirstStartWaitsForTheFolders(t *testing.T) {
	for name, row := range map[string]struct {
		found  connector.LaunchWithdrawal
		status Status
		code   string
		calls  []string
	}{
		"settled":              {fine(), Done, "", []string{"folders", "supersede", "changing", "start", "started", "answered"}},
		"refused":              {connector.LaunchWithdrawal{Status: Refused, Code: "R"}, Refused, "R", []string{"folders"}},
		"unknown":              {connector.LaunchWithdrawal{Status: Unknown, Code: "U"}, Unknown, "U", []string{"folders"}},
		"done and not settled": {connector.LaunchWithdrawal{Status: Done}, Unknown, "", []string{"folders"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{folders: row.found, start: capability.ConnectionAnswer{Status: Done}}
			got, err := serve(t, w).Start(context.Background(), StartCommand{Launch: true})
			if err != nil || got.Status != row.status || got.Code != row.code {
				t.Fatal(got, err)
			}
			expect(t, w, row.calls...)
		})
	}
	// No other start asks for them.
	w := &world{start: capability.ConnectionAnswer{Status: Done}}
	if got, err := serve(t, w).Start(context.Background(), StartCommand{}); err != nil || got.Status != Done {
		t.Fatal(got, err)
	}
	expect(t, w, "supersede", "changing", "start", "started", "answered")
}

// The start is there to be withdrawn from before the folders are looked at.
func TestAStopOrAQuitDuringTheFoldersWithdrawsTheFirstStart(t *testing.T) {
	ctx := context.Background()
	for name, ends := range map[string]func(*world, *Service){
		"stop": func(_ *world, s *Service) {
			if got, err := s.Stop(ctx, StopCommand{By: Owner}); err != nil || got.Status != Done {
				t.Error(got, err)
			}
		},
		"quit": func(w *world, _ *Service) { w.set(func() { w.closed = true }) },
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{folders: fine(), start: capability.ConnectionAnswer{Status: Done}, stop: capability.ConnectionAnswer{Status: Done}, stopped: Done}
			s := serve(t, w)
			w.looking = func() { ends(w, s) }
			if got, err := s.Start(ctx, StartCommand{Launch: true}); err != nil || got.Status != Refused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
				t.Fatal(got, err)
			}
			if slices.Contains(w.noted(), "start") {
				t.Fatal(w.noted())
			}
		})
	}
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
			w.key = capability.KeyAnswer{Status: Unknown, Code: "K", Recovery: &connector.KeyRecovery{}}
		}, Unknown, KeySaved, "K",
			[]string{"reserve", "supersede", "changing", "key a", "release", "answered"}},
		"not shown": {func(w *world) { w.saves = saved("b") }, Unknown, KeySaved, codeStep,
			[]string{"reserve", "supersede", "changing", "key a", "release", "answered"}},
		"another computer": {func(w *world) { w.saves = saved("a").With("computer.generation", 9.0) }, Refused, ConnectAdmission,
			"AUTHORITY_CHANGE_IN_PROGRESS", []string{"reserve", "supersede", "changing", "key a", "release", "answered"}},
		"key refused": {func(w *world) { w.key = capability.KeyAnswer{Status: Refused, Code: "K"} }, Refused, KeySaved, "K",
			[]string{"reserve", "supersede", "changing", "key a", "release", "answered"}},
		"start refused": {func(w *world) { w.start = capability.ConnectionAnswer{Status: Refused, Code: "S"} }, Refused, Connecting, "S",
			[]string{"reserve", "supersede", "changing", "key a", "start held", "release", "answered"}},
		"start lost": {func(w *world) { w.start = capability.ConnectionAnswer{Status: Unknown, Code: "S"} }, Unknown, Connecting, "S",
			[]string{"reserve", "supersede", "changing", "key a", "start held", "started", "release", "answered"}},
		"connected": {func(*world) {}, Done, Connected, "",
			[]string{"reserve", "supersede", "changing", "key a", "start held", "started", "release", "answered"}},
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

// A Stop that the settings did not take holds Farol's own starts until the owner
// connected, or may have. A Connect that started nothing leaves the hold.
func TestOnlyAStartOfTheOwnerEndsTheHoldOfAnUnsavedStop(t *testing.T) {
	ctx := context.Background()
	start := func(s *Service) error { _, err := s.Start(ctx, StartCommand{}); return err }
	connect := func(s *Service) error { _, err := s.Connect(ctx, ConnectCommand{TunnelID: "a"}); return err }
	for name, row := range map[string]struct {
		change func(*world)
		asks   func(*Service) error
		holds  bool
	}{
		"started":              {func(*world) {}, start, false},
		"start unknown":        {func(w *world) { w.start.Status = Unknown }, start, false},
		"start refused":        {func(w *world) { w.start.Status = Refused }, start, true},
		"connected":            {func(*world) {}, connect, false},
		"key refused":          {func(w *world) { w.key.Status = Refused }, connect, true},
		"key unknown":          {func(w *world) { w.key.Status = Unknown }, connect, true},
		"connect unknown":      {func(w *world) { w.start.Status = Unknown }, connect, false},
		"connect refused last": {func(w *world) { w.start.Status = Refused }, connect, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{key: capability.KeyAnswer{Status: Done}, start: capability.ConnectionAnswer{Status: Done}, saves: saved("a"),
				stop: capability.ConnectionAnswer{Status: Done}, stopped: Refused}
			row.change(w)
			s := serve(t, w)
			if _, err := s.Stop(ctx, StopCommand{By: Owner}); err != nil {
				t.Fatal(err)
			}
			w.told(t, connector.StopUnsaved)
			if err := row.asks(s); err != nil {
				t.Fatal(err)
			}
			if row.holds {
				w.told(t, connector.StopUnsaved)
			} else {
				w.told(t, 0)
			}
		})
	}
}

// The folder flow's start is no word of the owner: the resume admits it, and is
// told of no Connect. One that is not admitted does nothing at all.
func TestTheFolderFlowsStartIsAdmittedByTheResume(t *testing.T) {
	ctx := context.Background()
	w := &world{start: capability.ConnectionAnswer{Status: Done}}
	s := serve(t, w)
	if got, err := s.Start(ctx, StartCommand{Resume: true}); err != nil || got.Status != Done {
		t.Fatal(got, err)
	}
	expect(t, w, "gives back", "supersede", "changing", "start change", "answered")
	w = &world{keeps: connector.RefusedDisconnected}
	s = serve(t, w)
	if got, err := s.Start(ctx, StartCommand{Resume: true}); err != nil || got.Status != Refused || got.Code != "CONNECTOR_STOPPED_BY_OWNER" {
		t.Fatal(got, err)
	}
	expect(t, w, "gives back")
}

// An update's Stop that withdraws the owner's Connect is no word of his: Connect
// stays his last one, and ends the hold, unless he disconnects after it.
func TestAnUpdateThatWithdrewAConnectLeavesNoHold(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		since []Stopper
		want  connector.StopRecord
	}{
		"an update's Stop":                {[]Stopper{Update}, 0},
		"an update's, and his after that": {[]Stopper{Update, Owner}, connector.StopUnsaved},
		"his, and an update's after that": {[]Stopper{Owner, Update}, connector.StopUnsaved},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{stop: capability.ConnectionAnswer{Status: Done}, stopped: Refused, starting: make(chan struct{}),
				lateAfter: make(chan struct{}), late: &capability.ConnectionAnswer{Status: Unknown, Code: "S"}}
			s := serve(t, w)
			ended := make(chan error, 1)
			go func() { _, err := s.Start(ctx, StartCommand{}); ended <- err }()
			<-w.starting
			for _, by := range row.since {
				if _, err := s.Stop(ctx, StopCommand{By: by}); err != nil {
					t.Fatal(err)
				}
			}
			// The resume holds since a Disconnect before all of it.
			w.set(func() { w.record = connector.StopUnsaved })
			close(w.lateAfter)
			if err := <-ended; err != nil {
				t.Fatal(err)
			}
			w.told(t, row.want)
		})
	}
}

// The start is answered as unknown only after a Stop withdrew it and ended
// unsaved: the Stop is the owner's later word, and its hold stands.
func TestAStartThatAStopWithdrewLeavesItsHold(t *testing.T) {
	ctx := context.Background()
	for name, asks := range map[string]func(*Service) error{
		"start":   func(s *Service) error { _, err := s.Start(ctx, StartCommand{}); return err },
		"connect": func(s *Service) error { _, err := s.Connect(ctx, ConnectCommand{TunnelID: "a"}); return err },
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{key: capability.KeyAnswer{Status: Done}, saves: saved("a"),
				starting: make(chan struct{}), lateAfter: make(chan struct{}),
				late: &capability.ConnectionAnswer{Status: Unknown, Code: "S"},
				stop: capability.ConnectionAnswer{Status: Done}, stopped: Refused}
			s := serve(t, w)
			ended := make(chan error, 1)
			go func() { ended <- asks(s) }()
			<-w.starting
			if _, err := s.Stop(ctx, StopCommand{By: Owner}); err != nil {
				t.Fatal(err)
			}
			close(w.lateAfter)
			if err := <-ended; err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(w.noted(), "started") {
				t.Fatal("the start was not told", w.noted())
			}
			w.told(t, connector.StopUnsaved)
		})
	}
}
