package update

import (
	"testing"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// A caller that gives up stops waiting and stops nothing: the effect is still
// handed out, answered and shown.
func TestAWaitingCommandThatIsGivenUpGoesOn(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		check := f.start("release.update.check", map[string]any{"deadlineMillis": within(time.Second), "manual": true})
		f.answer(rules.Publish, doneBody)
		discover := f.take(rules.Discover)
		time.Sleep(time.Second)
		is(t, result(t, check), "unknown", "update_command_pending")
		// No caller waits any more; the view still tells.
		if state := f.state(); state.View.Phase != "checking" || state.Pending != 0 {
			t.Fatalf("%+v", state)
		}
		is(t, f.reply(discover, offering), "ok", "")
		f.answer(rules.Publish, doneBody)
		if state := f.state(); state.View.Phase != "available" || state.Pending != 0 {
			t.Fatalf("%+v", state)
		}
	})
}
