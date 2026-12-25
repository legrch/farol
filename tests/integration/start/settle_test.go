// What makes a saved unknown start known again, over the same settings owner and
// file as the recorded rows: a fresh start of the core, and a confirmed Stop.
package start_test

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	owner "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connectiondesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connection"
	adapter "github.com/legrch/farol/apps/engine/modules/computer/desktop/start"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const uncertain = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"

// lostStart is a process over the stopped connector whose start came to no known
// end at that step.
func lostStart(t *testing.T, step string) *desktop {
	t.Helper()
	texts, _ := fixture(t)
	d := open(t, row{Ports: map[string]string{step: "unknown"}}, texts["stopped"])
	d.unknownStart()
	return d
}

func (d *desktop) unknownStart() {
	d.t.Helper()
	if got := answered(d.run("start")); got != uncertain || d.saved().Connector.Runtime.State != connector.RuntimeUnknown {
		d.t.Fatal("no unknown start:", got)
	}
}

func (d *desktop) saved() connector.Settings {
	d.t.Helper()
	held, err := settings.Held(adapter.Records{Settings: d.owner}.Current(context.Background()))
	must(d.t, err)
	return held
}

// settled requires a stopped connector that admits a plain start.
func (d *desktop) settled() {
	d.t.Helper()
	held := d.saved()
	if held.Connector.Runtime != nil || held.Uncertain() {
		d.t.Fatalf("not settled: %+v %+v", held.Connector.Runtime, held.Connect)
	}
	d.row, d.running = row{}, false
	if got := answered(d.run("start")); got != "ok" {
		d.t.Fatal("the start after it:", got, d.events)
	}
}

// next is another process over the same folder.
func (d *desktop) next(script row) *desktop {
	d.t.Helper()
	return compose(d.t, d.root, script)
}

func TestAFreshStartSettlesASavedUnknownStart(t *testing.T) {
	for _, step := range []string{"configure", "start"} {
		t.Run(step, func(t *testing.T) {
			first := lostStart(t, step)
			before := first.digest()
			// Another startup mode says nothing about the earlier run.
			normal := first.next(row{})
			if got := answered(normal.run("start")); got != uncertain || normal.digest() != before {
				t.Fatal("a normal start:", got)
			}
			fresh := normal.next(row{Setup: setup{FreshStart: true}})
			held := fresh.saved()
			if held.Connect.OutcomeUnknown || held.Connector.Runtime != nil || held.Connector.Challenge != nil ||
				connector.Resumable(connector.Restorable{Settings: held}) {
				t.Fatalf("%+v %+v", held.Connector, held.Connect)
			}
			fresh.settled()
		})
	}
}

func TestAFreshStartKeepsTheFlagOfAPendingAppCheck(t *testing.T) {
	texts, _ := fixture(t)
	ready := open(t, row{}, texts["stopped"])
	if got := answered(ready.run("start")); got != "ok" {
		t.Fatal(got)
	}
	marked, err := ready.owner.Change(context.Background(), owner.ChangeCommand{Rule: settings.Recorded(
		func(s connector.Settings) (connector.Delta, error) { return connector.RecordPending(s, started) })})
	must(t, err)
	if marked.Status != owner.Done {
		t.Fatal(marked.Code)
	}
	lost := ready.next(row{Ports: map[string]string{"configure": "unknown"}})
	lost.unknownStart()
	fresh := lost.next(row{Setup: setup{FreshStart: true}})
	held := fresh.saved()
	if held.Connector.Runtime != nil || !held.Connector.AppPending() || !held.Connect.OutcomeUnknown || held.Uncertain() {
		t.Fatalf("%+v %+v", held.Connector, held.Connect)
	}
	fresh.settled()
}

func TestAFreshStartThatCannotWriteLeavesTheUnknownToTheNext(t *testing.T) {
	first := lostStart(t, "configure")
	before := first.digest()
	failed := first.next(row{Setup: setup{FreshStart: true, SaveFails: true}})
	if got := answered(failed.run("start")); got != uncertain || failed.digest() != before {
		t.Fatal("over a failed write:", got)
	}
	failed.next(row{Setup: setup{FreshStart: true}}).settled()
}

func TestACoreThatDiesAfterSettlingHasNothingLeftToSettle(t *testing.T) {
	first := lostStart(t, "configure")
	before := first.digest()
	func() {
		defer func() {
			if _, expected := recover().(death); !expected {
				t.Fatal("the process did not die in its write")
			}
		}()
		first.next(row{Crash: "saved", Setup: setup{FreshStart: true}})
	}()
	written := first.digest()
	if written == before {
		t.Fatal("nothing was written")
	}
	second := first.next(row{Setup: setup{FreshStart: true}})
	if second.digest() != written {
		t.Fatal("settled twice")
	}
	second.settled()
}

// quiet is everything around the connection that a Stop does not decide by.
type quiet struct{}

func (quiet) Launch(context.Context, capability.ConnectionLaunch) (string, error) { return "", nil }
func (quiet) CalledOff(context.Context, capability.ConnectionDrain) (string, error) {
	return "", nil
}
func (quiet) Answered()                     {}
func (quiet) Supersede()                    {}
func (quiet) Started(context.Context)       {}
func (quiet) Stop(context.Context) error    { return nil }
func (quiet) Stopped(capability.StopRecord) {}
func (quiet) Ended(bool)                    {}
func (quiet) GivesBack() connector.Refusal  { return "" }
func (quiet) Suspend()                      {}
func (quiet) Wake()                         {}
func (quiet) View(context.Context) (connector.FolderCheck, bool) {
	return "", false
}
func (quiet) Close(context.Context) error                     { return nil }
func (quiet) Ticker(time.Duration) (<-chan time.Time, func()) { return nil, func() {} }
func (quiet) Timer(time.Duration) (<-chan time.Time, func() bool) {
	return nil, func() bool { return true }
}

// slot is the connector's, which no check asks for here.
type slot struct{}

func (slot) Stop() func() { return func() {} }

// halts is the Stop as the desktop asks it, over this process's start owner.
func (d *desktop) halts(by connection.Stopper) *connection.StopResult {
	d.t.Helper()
	around := connection.New(connection.Dependencies{
		Records: adapter.Records{Settings: d.owner}, Starts: connectiondesktop.Starts{Owner: d.service},
		Resume: quiet{}, Taken: func() bool { return false }, Busy: func() bool { return false },
		Receipts: d, Desktop: d, Slot: slot{}, Timers: quiet{}, Now: time.Now, NewID: d.id,
		CommandsEnded: func(context.Context, time.Duration) bool { return true },
	})
	defer func() {
		_, err := around.Close(context.Background(), connection.CloseCommand{})
		must(d.t, err)
	}()
	result, err := around.Stop(context.Background(), connection.StopCommand{By: by})
	must(d.t, err)
	return result
}

func TestAConfirmedStopSettlesAnUnknownStart(t *testing.T) {
	for _, by := range []connection.Stopper{connection.Owner, connection.Update} {
		t.Run(string(by), func(t *testing.T) {
			d := lostStart(t, "start")
			d.row = row{}
			result := d.halts(by)
			if result.Status != connection.Done || (result.Drain != "") != (by == connection.Update) {
				t.Fatal(result.Status, result.Code, d.events)
			}
			d.settled()
		})
	}
}

// A fresh session that has no start under way and no tunnel closes its own
// session alone, which confirms its Stop as well.
func TestAFreshSessionsStopSettlesWhatItsStartCouldNotWrite(t *testing.T) {
	first := lostStart(t, "configure")
	d := first.next(row{Setup: setup{Fresh: true, FreshStart: true, SaveFails: true}})
	if result := d.halts(connection.Owner); result.Status != connection.Done {
		t.Fatal(result.Status, result.Code, d.events)
	}
	d.settled()
}

func TestAStopThatDoesNotEndTheStartKeepsItUnknown(t *testing.T) {
	for name, stop := range map[string]struct {
		by     connection.Stopper
		script row
		status connection.Status
		code   string
	}{
		"the Stop not marked":    {connection.Owner, row{Ports: map[string]string{"begin-stop": "fail"}}, connection.Unknown, "CONNECTOR_STOP_UNCONFIRMED"},
		"members not waited for": {connection.Owner, row{Ports: map[string]string{"wait-stop": "fail"}}, connection.Unknown, "CONNECTOR_STOP_UNCONFIRMED"},
		"the client not ended":   {connection.Owner, row{Ports: map[string]string{"tunnel-stop": "fail"}}, connection.Unknown, "CONNECTOR_STOP_UNCONFIRMED"},
		"the session not closed": {connection.Owner, row{Ports: map[string]string{"close-session": "fail"}}, connection.Unknown, "CONNECTOR_STOP_UNCONFIRMED"},
		"the Stop not confirmed": {connection.Owner, row{Ports: map[string]string{"confirm-stop": "fail"}}, connection.Unknown, "CONNECTOR_STOP_UNCONFIRMED"},
		// The tunnel owner still holds an effect without a known end.
		"an unresolved effect": {connection.Owner, row{Setup: setup{Unresolved: true}}, connection.Unknown, uncertain},
		// Quit records nothing: the next fresh start settles.
		"a Quit": {connection.Quit, row{}, connection.Done, ""},
	} {
		t.Run(name, func(t *testing.T) {
			d := lostStart(t, "start")
			d.row = stop.script
			before := d.digest()
			result := d.halts(stop.by)
			if result.Status != stop.status || result.Code != stop.code || d.digest() != before {
				t.Fatal(result.Status, result.Code, d.events)
			}
		})
	}
}
