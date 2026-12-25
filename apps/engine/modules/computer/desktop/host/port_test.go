package host

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	authority "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func pushed(t *testing.T, owner *app.Service, counter uint64, snapshot app.Snapshot) {
	t.Helper()
	if _, err := owner.Push(context.Background(), app.PushCommand{Counter: counter, Snapshot: snapshot}); err != nil {
		t.Fatal(err)
	}
}

func TestEveryOwnerReadsTheSameFacts(t *testing.T) {
	owner := app.New(app.Dependencies{})
	told := 0
	desktop := Desktop{Owner: owner, Notify: func() { told++ }}
	if !desktop.Closed() || !desktop.AgentActive() || !desktop.Configuring() || desktop.Fresh() || desktop.Fence() != nil {
		t.Fatal("not careful before the first push")
	}
	if _, err := desktop.Resources(context.Background()); err == nil {
		t.Fatal("resources before the first push")
	}
	if _, ok := desktop.Quiet(); ok {
		t.Fatal("quiet before the first push")
	}
	if _, ok := desktop.QuietForUpdate(); ok {
		t.Fatal("an update before the first push")
	}
	pushed(t, owner, 1, app.Snapshot{Fresh: true, Fence: &connector.FenceRecovery{Status: "recovered"},
		Resources: &app.Resources{Executable: "/app/run", Directory: "/app/code"}})
	if desktop.Closed() || desktop.AgentActive() || desktop.Configuring() || !desktop.Fresh() || desktop.Fence().Status != "recovered" {
		t.Fatal("not the pushed facts")
	}
	if named, err := desktop.Resources(context.Background()); err != nil || named.Entry != "/app/code/computer-mcp.cjs" {
		t.Fatal(named, err)
	}
	release, ok := desktop.Quiet()
	if !ok {
		t.Fatal("not quiet")
	}
	release()
	if _, err := owner.Enter(context.Background(), app.EnterCommand{Operation: "one", Kind: app.CodexTask}); err != nil {
		t.Fatal(err)
	}
	if got := desktop.Facts(); got != (capability.ResumeFacts{Task: true}) {
		t.Fatalf("%+v", got)
	}
	desktop.Changed()
	Desktop{Owner: owner}.Changed()
	if told != 1 {
		t.Fatal(told)
	}
	if _, ok := desktop.QuietForUpdate(); ok {
		t.Fatal("an update over a task")
	}
	if _, err := owner.Leave(context.Background(), app.LeaveCommand{Operation: "one"}); err != nil {
		t.Fatal(err)
	}
	leave, begun := desktop.Work()
	if !begun || desktop.Quitting() {
		t.Fatal("work over an open desktop", begun)
	}
	if _, ok := desktop.QuietForUpdate(); ok {
		t.Fatal("an update over work")
	}
	leave()
	pushed(t, owner, 2, app.Snapshot{Quit: true})
	if !desktop.Quitting() {
		t.Fatal("no Quit")
	}
	if _, ok := desktop.Quiet(); ok {
		t.Fatal("a drain after Quit")
	}
	if release, ok := desktop.QuietForUpdate(); !ok {
		t.Fatal("no update at Quit")
	} else {
		if _, begun := desktop.Work(); begun {
			t.Fatal("work under an update")
		}
		release()
	}
}

// The authority's owner records the Agent before it frees the reservation, so
// that no holder of it can see the reservation free and the fact old.
func TestAnAgentAdmissionIsReleasedIntoTheFacts(t *testing.T) {
	owner := app.New(app.Dependencies{})
	desktop := Desktop{Owner: owner}
	pushed(t, owner, 1, app.Snapshot{})
	changes := authority.New(authority.Dependencies{Desktop: desktop})
	held, err := changes.Hold(context.Background(), authority.HoldCommand{Holder: authority.AgentAdmission})
	if err != nil || held.Release == nil {
		t.Fatal(err)
	}
	held.Release(authority.Released{AgentRunning: true})
	taken, err := changes.Taken(context.Background(), authority.TakenQuery{})
	if err != nil || taken.Taken || !desktop.AgentActive() {
		t.Fatal(taken, desktop.AgentActive())
	}
	pushed(t, owner, 2, app.Snapshot{})
	if desktop.AgentActive() {
		t.Fatal("the pushed end is not taken")
	}
}

func TestWhatTheTunnelClientIsGivenIsKnownOnceItWasPushed(t *testing.T) {
	owner := app.New(app.Dependencies{})
	desktop := Desktop{Owner: owner}
	if _, _, known := desktop.Directories(); known || desktop.Shipped() != nil || desktop.Runtime() != "" {
		t.Fatal("known before the first push")
	}
	// One of the two folders is not enough.
	pushed(t, owner, 1, app.Snapshot{Resources: &app.Resources{Executable: "/run", Directory: "/code", Home: "/home"}})
	if _, _, known := desktop.Directories(); known {
		t.Fatal("known without a temporary folder")
	}
	carried := &client.TunnelExecutable{Path: "/client", SHA256: "digest"}
	pushed(t, owner, 2, app.Snapshot{Resources: &app.Resources{Executable: "/run", Directory: "/code", Home: "/home", Temp: "/temp",
		Client: carried, Runtime: "installed"}})
	carried.Path = "/moved"
	home, temp, known := desktop.Directories()
	if !known || home != "/home" || temp != "/temp" || *desktop.Shipped() != (client.TunnelExecutable{Path: "/client", SHA256: "digest"}) || desktop.Runtime() != "installed" {
		t.Fatal(home, temp, known, desktop.Shipped(), desktop.Runtime())
	}
}
