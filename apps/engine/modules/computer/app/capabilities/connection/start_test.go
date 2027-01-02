package connection

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestAStartTakesTheConnectorOverAndIsRefusedWhileClosed(t *testing.T) {
	ctx := context.Background()
	w := &world{
		closed: true,
		start: capabilityport.ConnectionAnswer{
			Status:   Done,
			Evidence: &connection.Evidence{BuildID: "b"},
		},
	}
	s := serve(t, w)
	if got := s.Start(ctx, StartCommand{}); got.Status != Refused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal(got)
	}
	expect(t, w)
	w.set(func() { w.closed = false })
	if got := s.Start(ctx, StartCommand{Repair: true}); got.Status != Done || got.Evidence.BuildID != "b" {
		t.Fatal(got)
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
		"settled": {fine(), Done, "", []string{"folders", "supersede", "changing", "start", "started", "answered"}},
		"refused": {connector.LaunchWithdrawal{
			Status: Refused,
			Code:   "R",
		}, Refused, "R", []string{"folders"}},
		"unknown": {connector.LaunchWithdrawal{
			Status: Unknown,
			Code:   "U",
		}, Unknown, "U", []string{"folders"}},
		"done and not settled": {connector.LaunchWithdrawal{Status: Done}, Unknown, "", []string{"folders"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{
				folders: row.found,
				start:   capabilityport.ConnectionAnswer{Status: Done},
			}
			got := serve(t, w).Start(context.Background(), StartCommand{Launch: true})
			if got.Status != row.status || got.Code != row.code {
				t.Fatal(got)
			}
			expect(t, w, row.calls...)
		})
	}
	// No other start asks for them.
	w := &world{start: capabilityport.ConnectionAnswer{Status: Done}}
	if got := serve(t, w).Start(context.Background(), StartCommand{}); got.Status != Done {
		t.Fatal(got)
	}
	expect(t, w, "supersede", "changing", "start", "started", "answered")
}

// The start is there to be withdrawn from before the folders are looked at.
func TestAStopOrAQuitDuringTheFoldersWithdrawsTheFirstStart(t *testing.T) {
	ctx := context.Background()
	for name, ends := range map[string]func(*world, *Capability){
		"stop": func(_ *world, s *Capability) {
			if got := s.Stop(ctx, StopCommand{By: connection.Owner}); got.Status != Done {
				t.Error(got)
			}
		},
		"quit": func(w *world, _ *Capability) { w.set(func() { w.closed = true }) },
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{
				folders: fine(),
				start:   capabilityport.ConnectionAnswer{Status: Done},
				stop:    capabilityport.ConnectionAnswer{Status: Done},
				stopped: Done,
			}
			s := serve(t, w)
			w.looking = func() { ends(w, s) }
			if got := s.Start(ctx, StartCommand{Launch: true}); got.Status != Refused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
				t.Fatal(got)
			}
			if slices.Contains(w.noted(), "start") {
				t.Fatal(w.noted())
			}
		})
	}
}

// Until a Stop has ended, a click on Start is refused as saving and connecting
// is, and no connection check begins.
func TestNothingBeginsWhileAStopIsUnderWay(t *testing.T) {
	ctx := context.Background()
	w := &world{
		stop:    capabilityport.ConnectionAnswer{Status: Done},
		stopped: Done,
		start:   capabilityport.ConnectionAnswer{Status: Done},
		halting: make(chan struct{}),
		halted:  make(chan struct{}),
	}
	s := serve(t, w)
	ended := make(chan *StopResult, 1)
	go func() {
		got := s.Stop(ctx, StopCommand{By: connection.Owner})
		ended <- got
	}()
	<-w.halting
	for _, repair := range []bool{false, true} {
		if got := s.Start(ctx, StartCommand{Repair: repair}); got.Status != Refused || got.Code != "CONNECTOR_ALREADY_RUNNING" {
			t.Fatal(got)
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
	expect(t, w, "resume stop", "stopping", "stop owner", "record stop", "resume stopped")
	w.set(func() {
		if w.withheld != 0 {
			t.Error("still withheld", w.withheld)
		}
	})
	if got := s.Start(ctx, StartCommand{}); got.Status != Done {
		t.Fatal(got)
	}
}

// A Stop finds the start of the owner's own click, however far it got.
func TestAStopWithdrawsAStart(t *testing.T) {
	ctx := context.Background()
	w := &world{
		starting: make(chan struct{}),
		stop:     capabilityport.ConnectionAnswer{Status: Done},
		stopped:  Done,
	}
	s := serve(t, w)
	ended := make(chan connection.Outcome, 1)
	go func() {
		got := s.Start(ctx, StartCommand{})
		ended <- got
	}()
	<-w.starting
	s.Stop(ctx, StopCommand{By: connection.Owner})
	if got := <-ended; got.Status != Refused || got.Code != "WITHDRAWN" {
		t.Fatal(got)
	}
}

// A Stop that the settings did not take holds Farol's own starts until the owner
// connected, or may have. A Connect that started nothing leaves the hold.
func TestOnlyAStartOfTheOwnerEndsTheHoldOfAnUnsavedStop(t *testing.T) {
	ctx := context.Background()
	start := func(s *Capability) { s.Start(ctx, StartCommand{}) }
	connect := func(s *Capability) { s.Connect(ctx, windowCommand()) }
	for name, row := range map[string]struct {
		change func(*world)
		asks   func(*Capability)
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
			w := &world{
				key:      capabilityport.KeyAnswer{Status: Done},
				start:    capabilityport.ConnectionAnswer{Status: Done},
				document: withClient(first()),
				saves:    saved("tunnel").With("revision", 3.0),
				stop:     capabilityport.ConnectionAnswer{Status: Done},
				stopped:  Refused,
			}
			row.change(w)
			s := serve(t, w)
			s.Stop(ctx, StopCommand{By: connection.Owner})
			w.told(t, connector.StopUnsaved)
			row.asks(s)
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
	w := &world{start: capabilityport.ConnectionAnswer{Status: Done}}
	s := serve(t, w)
	if got := s.Start(ctx, StartCommand{Resume: true}); got.Status != Done {
		t.Fatal(got)
	}
	expect(t, w, "gives back", "supersede", "changing", "start change", "answered")
	w = &world{keeps: domain.ErrConnectorDisconnected}
	s = serve(t, w)
	if got := s.Start(ctx, StartCommand{Resume: true}); got.Status != Refused || got.Code != "CONNECTOR_STOPPED_BY_OWNER" {
		t.Fatal(got)
	}
	expect(t, w, "gives back")
}

// The start is answered as unknown only after a Stop withdrew it and ended
// unsaved: the Stop is the owner's later word, and its hold stands.
func TestAStartThatAStopWithdrewLeavesItsHold(t *testing.T) {
	ctx := context.Background()
	for name, asks := range map[string]func(*Capability){
		"start":   func(s *Capability) { s.Start(ctx, StartCommand{}) },
		"connect": func(s *Capability) { s.Connect(ctx, windowCommand()) },
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{
				key:       capabilityport.KeyAnswer{Status: Done},
				document:  withClient(first()),
				saves:     saved("tunnel").With("revision", 3.0),
				starting:  make(chan struct{}),
				lateAfter: make(chan struct{}),
				late: &capabilityport.ConnectionAnswer{
					Status: Unknown,
					Code:   "S",
				},
				stop:    capabilityport.ConnectionAnswer{Status: Done},
				stopped: Refused,
			}
			s := serve(t, w)
			ended := make(chan struct{})
			go func() { asks(s); close(ended) }()
			<-w.starting
			s.Stop(ctx, StopCommand{By: connection.Owner})
			close(w.lateAfter)
			<-ended
			if !slices.Contains(w.noted(), "started") {
				t.Fatal("the start was not told", w.noted())
			}
			w.told(t, connector.StopUnsaved)
		})
	}
}

func TestAnOwnersStopDuringConnectKeepsItsHold(t *testing.T) {
	ctx := context.Background()

	w := &world{
		stop:      capabilityport.ConnectionAnswer{Status: Done},
		stopped:   Refused,
		starting:  make(chan struct{}),
		lateAfter: make(chan struct{}),
		late: &capabilityport.ConnectionAnswer{
			Status: Unknown,
			Code:   "S",
		},
	}
	s := serve(t, w)
	ended := make(chan struct{})
	go func() { s.Start(ctx, StartCommand{}); close(ended) }()
	<-w.starting

	s.Stop(ctx, StopCommand{By: connection.Owner})
	// The resume holds since a Disconnect before all of it.
	w.set(func() { w.record = connector.StopUnsaved })
	close(w.lateAfter)
	<-ended
	w.told(t, connector.StopUnsaved)
}
