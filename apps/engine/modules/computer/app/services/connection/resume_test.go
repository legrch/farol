package connection

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestTheLaunchIsNotSpentWhileClosed(t *testing.T) {
	ctx := context.Background()
	w := &world{closed: true, run: "started", folders: fine()}
	s := serve(t, w)
	if got, err := s.Launch(ctx, LaunchCommand{}); err != nil || got.Status != Refused || got.Run != "" || got.Folders != nil {
		t.Fatal(got, err)
	}
	expect(t, w)
	w.set(func() { w.closed = false })
	if got, err := s.Launch(ctx, LaunchCommand{}); err != nil || got.Status != Done || got.Run != "started" {
		t.Fatal(got, err)
	}
	// The one launch was made: neither a folder nor the connection is looked at.
	made := w.noted()
	if got, err := s.Launch(ctx, LaunchCommand{MayStart: true, Successor: true}); err != nil || got.Status != Done || got.Run != runSkipped || got.Folders != nil {
		t.Fatal(got, err)
	}
	expect(t, w, made...)
}

func TestAnUnknownRunOfTheLaunchIsAnUnknownAnswer(t *testing.T) {
	s := serve(t, &world{run: runUnknown, folders: fine()})
	if got, err := s.Launch(context.Background(), LaunchCommand{MayStart: true}); err != nil || got.Status != Unknown || got.Code == "" || got.Run != runUnknown {
		t.Fatal(got, err)
	}
}

// The folders come first, and what the cores before this one started is counted
// before anything is started.
func TestTheLaunchHandsOverTheRestartsFirst(t *testing.T) {
	w := &world{run: "started", folders: fine()}
	s := serve(t, w)
	command := LaunchCommand{Successor: true, Restarts: connector.Restarts{1}}
	if _, err := s.Launch(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	expect(t, w, "folders", "inherit", "launch", "launched")

	// A start that something busy holds back is still the launch's.
	w = &world{run: runWaiting, folders: fine()}
	if _, err := serve(t, w).Launch(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	expect(t, w, "folders", "inherit", "launch")
}

// Only settled folders and a host that allows it let the resume start. It is
// asked all the same, for it looks after a file mark.
func TestOnlySettledFoldersLetTheLaunchStart(t *testing.T) {
	vanished := fine()
	vanished.Vanished = 1
	kept := func(status Status, code string) capability.LaunchWithdrawal {
		return capability.LaunchWithdrawal{Status: status, Code: code, Vanished: 1}
	}
	for name, row := range map[string]struct {
		found            capability.LaunchWithdrawal
		mayStart, starts bool
	}{
		"all there":                 {fine(), true, true},
		"one gone and withdrawn":    {vanished, true, true},
		"the authority is held":     {kept(Refused, "AUTHORITY_CHANGE_IN_PROGRESS"), true, false},
		"the connector runs":        {kept(Refused, "CONNECTOR_STOP_REQUIRED"), true, false},
		"unknown":                   {kept(Unknown, "SETTINGS_WRITE_FAILED"), true, false},
		"done and not settled":      {kept(Done, ""), true, false},
		"the host allows no start":  {vanished, false, false},
		"neither of the two allows": {kept(Unknown, "SETTINGS_WRITE_FAILED"), false, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{run: runSkipped, folders: row.found}
			got, err := serve(t, w).Launch(context.Background(), LaunchCommand{Environment: "e", BuildEnvironment: "b",
				PreviousRunClean: true, Successor: true, MayStart: row.mayStart})
			if err != nil || got.Status != Done || got.Folders == nil || !reflect.DeepEqual(*got.Folders, row.found) {
				t.Fatal(got, err)
			}
			expect(t, w, "folders", "inherit", "launch", "launched")
			if want := (capability.ConnectionLaunch{Environment: "e", BuildEnvironment: "b", PreviousRunClean: true, Successor: true, Settled: row.starts}); w.asked != want {
				t.Fatalf("asked %+v, want %+v", w.asked, want)
			}
		})
	}
}

// A Quit that begins while the folders are looked at starts nothing. An update
// that is called off leaves the launch to be asked for again.
func TestAQuitDuringTheWithdrawalStartsNothing(t *testing.T) {
	ctx := context.Background()
	w := &world{run: "started", folders: fine()}
	w.looking = func() { w.set(func() { w.closed = true }) }
	s := serve(t, w)
	got, err := s.Launch(ctx, LaunchCommand{MayStart: true})
	if err != nil || got.Status != Refused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || got.Run != "" || got.Folders == nil {
		t.Fatal(got, err)
	}
	expect(t, w, "folders")
	w.looking = nil
	w.set(func() { w.closed = false })
	if got, err := s.Launch(ctx, LaunchCommand{MayStart: true}); err != nil || got.Run != "started" {
		t.Fatal(got, err)
	}
}

func TestNothingIsStartedForACallerThatLeftDuringTheWithdrawal(t *testing.T) {
	ctx, leave := context.WithCancel(context.Background())
	w := &world{run: runSkipped, folders: fine(), looking: leave}
	if _, err := serve(t, w).Launch(ctx, LaunchCommand{MayStart: true}); err != nil {
		t.Fatal(err)
	}
	if w.asked.Settled {
		t.Fatal("a start was allowed")
	}
}

// Two launches at once make one withdrawal and one resume, and nothing of this
// service is locked meanwhile: the window looks and the owner takes over.
func TestTwoLaunchesAtOnceAreOne(t *testing.T) {
	ctx := context.Background()
	looking, looked := make(chan struct{}), make(chan struct{})
	w := &world{run: "started", folders: fine(), looking: func() { close(looking); <-looked }}
	s := serve(t, w)
	first := make(chan *LaunchResult, 1)
	go func() {
		got, _ := s.Launch(ctx, LaunchCommand{MayStart: true})
		first <- got
	}()
	<-looking
	if got, err := s.Launch(ctx, LaunchCommand{MayStart: true}); err != nil || got.Status != Done || got.Run != runSkipped || got.Folders != nil {
		t.Fatal(got, err)
	}
	if _, err := s.Watch(ctx, WatchQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Supersede(ctx, SupersedeCommand{}); err != nil {
		t.Fatal(err)
	}
	close(looked)
	if got := <-first; got == nil || got.Run != "started" || got.Folders == nil {
		t.Fatal(got)
	}
	// The takeover reached the resume before the launch did, which then starts
	// nothing (app/services/resume).
	expect(t, w, "folders", "supersede", "launch", "launched")
}

// The owner's own start is refused over the authority that the folders hold. It
// still takes the connector over, so that Farol does not give the old connection
// back after it.
func TestAStartOfTheOwnerDuringTheWithdrawalKeepsTheLaunchFromStarting(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		asks  func(*Service) (Status, error)
		calls []string
	}{
		"save and connect": {func(s *Service) (Status, error) {
			got, err := s.Connect(ctx, ConnectCommand{TunnelID: "a"})
			return got.Status, err
		}, []string{"folders", "supersede", "reserve", "launch", "launched"}},
		"the folder flow": {func(s *Service) (Status, error) {
			got, err := s.Start(ctx, StartCommand{Resume: true})
			return got.Status, err
		}, []string{"folders", "supersede", "gives back", "launch", "launched"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{run: runSkipped, folders: fine(), taken: true, keeps: connector.RefusedStart}
			s := serve(t, w)
			w.looking = func() {
				if status, err := row.asks(s); err != nil || status != Refused {
					t.Error(status, err)
				}
			}
			if _, err := s.Launch(ctx, LaunchCommand{MayStart: true}); err != nil {
				t.Fatal(err)
			}
			expect(t, w, row.calls...)
		})
	}
}

// The first check of the folder failed and it is checked again: the start that
// follows is the launch's too, and only then the launch ends.
func TestAStartAfterARetriedCheckIsStillTheLaunchs(t *testing.T) {
	w := &world{run: "check-failed", restoring: true, folders: fine()}
	s := serve(t, w)
	if _, err := s.Launch(context.Background(), LaunchCommand{Successor: true}); err != nil {
		t.Fatal(err)
	}
	look := func() {
		t.Helper()
		if _, err := s.Watch(context.Background(), WatchQuery{}); err != nil {
			t.Fatal(err)
		}
	}
	look()
	expect(t, w, "folders", "inherit", "launch")
	w.set(func() { w.restoring = false })
	look()
	look()
	expect(t, w, "folders", "inherit", "launch", "launched")
}

func TestACalledOffUpdateGivesItsOwnDrainBackOnce(t *testing.T) {
	ctx := context.Background()
	w := &world{state: capability.ConnectionState{Running: true}, stop: capability.ConnectionAnswer{Status: Done}, stopped: Done, run: "started"}
	s := serve(t, w)
	first, err := s.Stop(ctx, StopCommand{By: Update})
	if err != nil || first.Drain == "" {
		t.Fatal(first, err)
	}
	second, err := s.Stop(ctx, StopCommand{By: Update})
	if err != nil || second.Drain == first.Drain {
		t.Fatal(second, err)
	}
	for _, row := range []struct{ drain, run string }{{"", "skipped"}, {first.Drain, "skipped"}, {second.Drain, "started"}, {second.Drain, "skipped"}} {
		if got, err := s.CalledOff(ctx, CalledOffCommand{Drain: row.drain}); err != nil || got.Status != Done || got.Run != row.run {
			t.Fatal(row, got, err)
		}
	}
}

// The desktop says that it is open again before it asks. Where that has not
// arrived the drain is kept for the next ask.
func TestADrainIsNotSpentOverAClosedDesktop(t *testing.T) {
	ctx := context.Background()
	w := &world{stop: capability.ConnectionAnswer{Status: Done}, stopped: Done, state: capability.ConnectionState{Running: true}, run: "started"}
	s := serve(t, w)
	stopped, err := s.Stop(ctx, StopCommand{By: Update})
	if err != nil || stopped.Drain == "" {
		t.Fatal(stopped, err)
	}
	w.set(func() { w.closed = true })
	for range 2 {
		if got, err := s.CalledOff(ctx, CalledOffCommand{Drain: stopped.Drain}); err != nil || got.Status != Refused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || got.Run != "" {
			t.Fatal(got, err)
		}
	}
	w.set(func() { w.closed = false })
	for _, run := range []string{"started", "skipped"} {
		if got, err := s.CalledOff(ctx, CalledOffCommand{Drain: stopped.Drain}); err != nil || got.Status != Done || got.Run != run {
			t.Fatal(run, got, err)
		}
	}
}

func TestACommandOfAnotherOwnerIsAnnouncedAndTheOwnerTakesOver(t *testing.T) {
	ctx := context.Background()
	w := &world{}
	s := serve(t, w)
	for _, answered := range []bool{false, true} {
		if _, err := s.Commanded(ctx, CommandedCommand{Answered: answered}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Supersede(ctx, SupersedeCommand{}); err != nil {
		t.Fatal(err)
	}
	expect(t, w, "changing", "answered", "supersede")
}
