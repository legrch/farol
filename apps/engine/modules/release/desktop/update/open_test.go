package update

import (
	"testing"
	"testing/synctest"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestOpenMakesTheOneServiceOfTheLifetime(t *testing.T) {
	bubble(t, func(f *fixture) {
		open := f.start("release.update.open", deadlined(map[string]any{"ports": ported("notice")}))
		service := f.adapter.current()
		// The same ports again answer what there is, without waiting.
		again := decode[wire.ReleaseUpdateState](t, f.call("release.update.open", deadlined(map[string]any{"ports": ported("notice")})))
		if !again.Initializing || f.adapter.current() != service {
			t.Fatalf("%+v", again)
		}
		is(t, f.call("release.update.open", deadlined(map[string]any{"ports": ported()})), "refused", "update_ports_mismatch")
		if f.adapter.current() != service {
			t.Fatal("another service")
		}
		f.answer(rules.RecoverRetained, nothing)
		if state := decode[wire.ReleaseUpdateState](t, result(t, open)); state.Initializing || state.View.Phase != "idle" {
			t.Fatalf("%+v", state)
		}
	})
}

// Giving up on open changes nothing: initialize goes on.
func TestOpenPastItsDeadlineIsUnknownAndInitializeGoesOn(t *testing.T) {
	bubble(t, func(f *fixture) {
		open := f.start("release.update.open", map[string]any{"deadlineMillis": within(time.Second), "ports": ported()})
		time.Sleep(time.Second)
		is(t, result(t, open), "unknown", "update_command_pending")
		f.answer(rules.RecoverRetained, nothing)
		synctest.Wait()
		if state := f.state(); state.Initializing || state.View.Phase != "idle" {
			t.Fatalf("%+v", state)
		}
	})
}

// Nothing runs before open: the adapter alone has no timer and no goroutine,
// which the bubble would report.
func TestNothingRunsBeforeOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.hangUp()
		if err := f.adapter.Shutdown(); err != nil || len(f.timers.all()) != 0 || f.adapter.current() != nil {
			t.Fatal(err)
		}
		is(t, f.call("release.update.open", deadlined(map[string]any{"ports": every()})), "unavailable", "update_unavailable")
	})
}
