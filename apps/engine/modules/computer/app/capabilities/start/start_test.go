package start

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func run(t *testing.T, s *Capability, intent connector.StartIntent) capabilityport.ConnectionAnswer {
	t.Helper()
	return s.startFor(context.Background(), intent)
}

func TestAStartRunsInItsOrder(t *testing.T) {
	w, s := newWorld(t, "stopped")
	outcome := run(t, s, connector.StartByOwner)
	want := []string{"original-stop", "verify", "key", "open", "prepare", "resources",
		"configure", "profile-write", "doctor", "resources", "start", "runtime:ready"}
	if outcome.Status != connector.RecordDone || outcome.Evidence == nil || !slices.Equal(w.calls(), want) {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	if w.reserved || w.claimed {
		t.Fatal("the start kept its reservation or slot")
	}
	// The client runs the server it was composed with, over this start's own
	// launch contract.
	if got := w.configured; got.Program != "/farol" || got.Command != "computer-mcp" || got.LaunchContract != "/launch" {
		t.Fatalf("%+v", got)
	}
}

func TestASecondStartIsRefusedAtOnce(t *testing.T) {
	w, s := newWorld(t, "stopped")
	var second, held capabilityport.ConnectionAnswer
	w.hooks["open"] = func() {
		second = run(t, s, connector.StartByOwner)
		held = run(t, s, connector.StartWithKey)
	}
	if first := run(t, s, connector.StartByOwner); first.Status != connector.RecordDone {
		t.Fatal(first.Code)
	}
	for _, outcome := range []capabilityport.ConnectionAnswer{second, held} {
		if outcome.Status != connector.RecordRefused || outcome.Code != string(domain.ErrConnectorRunning) {
			t.Fatal(outcome.Status, outcome.Code)
		}
	}
}

// Each effect of a start with the call during which a withdrawal still holds it
// back. An effect of a run that has no line fails the test: a new one needs its
// question before it and its line here. The rest are reads, the steps of one
// Stop after it began and the records of how something sent ended.
func TestEveryEffectIsAskedAbout(t *testing.T) {
	unasked := []string{"original-stop", "probe", "verify", "key", "resources",
		"wait-stop", "tunnel-stop", "close-session", "confirm-stop", "runtime:ready"}
	// The announcement of a Stop changes nothing.
	unasked = append(unasked, "closing")
	launch := [][2]string{
		{"open", "key"}, {"prepare", "open"}, {"configure", "resources"},
		{"profile-write", "writing"}, {"doctor", "diagnosing"}, {"start", "preparing"},
	}
	for name, c := range map[string]struct {
		document string
		command  connector.StartIntent
		answers  map[string]string
		effects  [][2]string
	}{
		"a start":  {"stopped", connector.StartByOwner, nil, append([][2]string{{"client", "probe"}}, launch...)},
		"a repair": {"ready", connector.RepairByOwner, nil, append([][2]string{{"begin-stop", "revision"}, {"stopped", "confirm-stop"}, {"client", "probe"}, {"app", "runtime:ready"}}, launch...)},
		"a resume of an unfit client": {"stopped", connector.ResumeAtLaunch, map[string]string{"verify": "fail"},
			[][2]string{{"stopped", "revision"}, {"client", "probe"}, {"stopped", "verify"}}},
		"a start without its key": {"stopped", connector.StartByOwner, map[string]string{"key": "missing"},
			[][2]string{{"client", "probe"}, {"credential", "key"}}},
	} {
		t.Run(name, func(t *testing.T) {
			world := func() (*world, *Capability) {
				w, s := newWorld(t, c.document)
				w.running = c.command.Repairs()
				maps.Copy(w.answers, c.answers)
				s.deps.Shipped = shippedClient{executable: &tunnel.Executable{
					Path:   "/shipped",
					SHA256: build,
				}}
				return w, s
			}
			w, s := world()
			run(t, s, c.command)
			made := map[string]int{}
			for _, event := range w.calls() {
				if !slices.Contains(unasked, event) {
					made[event]++
				}
			}
			listed := map[string]int{}
			for _, line := range c.effects {
				listed[line[0]]++
			}
			if !maps.Equal(made, listed) {
				t.Fatal("effects without a line, or lines without an effect", made, listed, w.calls())
			}
			for _, line := range c.effects {
				effect, during := line[0], line[1]
				w, s := world()
				at := -1
				w.hooks[during] = func() {
					if at < 0 {
						at = len(w.calls())
						withdraw(t, w, s)
					}
				}
				run(t, s, c.command)
				if at < 0 || slices.Contains(w.calls()[at:], effect) {
					t.Error(effect, "after a withdrawal during", during, w.calls())
				}
			}
		})
	}
}

func TestAStartAndARepairHaveARowOfTheirOwn(t *testing.T) {
	const done, repaired = `connection.start "" false`, `connection.repair "" false`
	for name, one := range map[string]struct {
		document string
		command  connector.StartIntent
		given    func(*world)
		rows     []string
	}{
		"the owner's": {"stopped", connector.StartByOwner, nil, []string{"You connection.start pending", done}},
		"of a launch": {"stopped", connector.ResumeAtLaunch, nil, []string{"Setup connection.start pending", done}},
		// The repair's own halt is part of it.
		"a repair": {"ready", connector.RepairByOwner, func(w *world) { w.running = true },
			[]string{"You connection.repair pending", repaired}},
		// A start of a change that holds already is that change's.
		"held": {"stopped", connector.StartWithKey, func(w *world) { w.reserved, w.claimed = true, true }, nil},
		"a taken slot": {"stopped", connector.StartByOwner, func(w *world) { w.claimed = true },
			[]string{"You connection.start pending", `connection.start "CONNECTOR_ALREADY_RUNNING" false`}},
		"a lost open": {"stopped", connector.StartByOwner, func(w *world) { w.answers["open"] = "bare" },
			[]string{"You connection.start pending", `connection.start "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN" true`}},
		"a failed doctor": {"stopped", connector.StartByOwner, func(w *world) { w.answers["doctor"] = "lost" },
			[]string{"You connection.start pending", `connection.start "CONNECTOR_DOCTOR_FAILED" false`}},
	} {
		w, s := newWorld(t, one.document)
		if one.given != nil {
			one.given(w)
		}
		run(t, s, one.command)
		t.Log(name)
		w.wrote(t, one.rows...)
	}
}

// The log reads an end without a code as done.
func TestWhatWasNotDoneIsNeverToldAsDone(t *testing.T) {
	for _, status := range []connector.RecordStatus{connector.RecordRefused, connector.RecordUnknown} {
		if end := startEnd(capabilityport.ConnectionAnswer{Status: status}); end.code != string(domain.ErrConnectorStart) {
			t.Fatal(status, end)
		}
	}
}

func TestStartRequiresRecoveryEvidenceForARecoveryAndRefusesAnUnknownIntent(t *testing.T) {
	for _, intent := range []connector.StartIntent{connector.RecoverAfterLoss, 255} {
		w, s := newWorld(t, "stopped")
		got := run(t, s, intent)
		if got.Status != connector.RecordRefused || got.Code != string(domain.ErrConnectorAuthority) || len(w.calls()) != 0 {
			t.Fatalf("intent %d: %v %v %v", intent, got.Status, got.Code, w.calls())
		}
	}
}

func TestConnectionStartIntents(t *testing.T) {
	for _, test := range []struct {
		asked capabilityport.ConnectionStart
		want  connector.StartIntent
	}{
		{capabilityport.ConnectionStart{}, connector.StartByOwner},
		{capabilityport.ConnectionStart{Repair: true}, connector.RepairByOwner},
		{capabilityport.ConnectionStart{Held: true}, connector.StartWithKey},
		{capabilityport.ConnectionStart{
			Held:   true,
			Repair: true,
		}, connector.RepairWithKey},
		{capabilityport.ConnectionStart{Change: true}, connector.StartAfterChange},
		{capabilityport.ConnectionStart{
			Change: true,
			Repair: true,
		}, connector.RepairAfterChange},
	} {
		if got := intent(test.asked); got != test.want {
			t.Errorf("%+v: intent %d, want %d", test.asked, got, test.want)
		}
	}
}

func TestResumeStartIntents(t *testing.T) {
	for _, test := range []struct {
		repair bool
		resume bool
		want   connector.StartIntent
	}{
		{false, false, connector.StartByOwner},
		{true, false, connector.RepairByOwner},
		{false, true, connector.ResumeAtLaunch},
		{true, true, connector.RepairAtLaunch},
	} {
		if got := intent(capabilityport.ConnectionStart{
			Repair: test.repair,
			Resume: test.resume,
		}); got != test.want {
			t.Errorf("%+v: intent %d", test, got)
		}
	}
}

type freshIDs func() string

func (f freshIDs) NewID() string {
	return f()
}
