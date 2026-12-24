package update

import (
	"testing"
	"testing/synctest"
	"time"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var errUnconfirmed = owner.ErrUnconfirmed

// The desktop's Close waits for what was issued, which the desktop still does.
func TestCloseWaitsForTheDownloadThatIsOut(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		transfer, download := f.downloading()
		closing := f.command("close")
		running(t, closing)
		// Another caller joins the one close.
		again := f.command("close")
		if effect := f.take(rules.CancelPending); effect.Effect != nil {
			t.Fatalf("%+v", effect)
		}
		is(t, f.reply(transfer, staged), "ok", "")
		f.perform(closing, nil)
		is(t, result(t, again), "ok", "")
		is(t, result(t, download), "ok", "")
		is(t, f.call("release.update.check", deadlined(map[string]any{"manual": true})), "ok", "")
		if f.poll() != nil {
			t.Fatal("a closed service issued an effect")
		}
	})
}

// A close that is given up goes on, and asking again joins it.
func TestACloseThatIsGivenUpIsAskedAgain(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("writeOnQuit"))
		written := f.start("release.update.onquit", deadlined(map[string]any{"enabled": true}))
		write := f.take(rules.WriteQuitPreference)
		first := f.start("release.update.close", map[string]any{"deadlineMillis": within(time.Second)})
		time.Sleep(time.Second)
		is(t, result(t, first), "unknown", "update_command_pending")
		second := f.command("close")
		running(t, second)
		is(t, f.reply(write, map[string]any{"result": "confirmed", "enabled": true, "scope": "install-on-normal-quit"}), "ok", "")
		is(t, f.perform(second, nil), "ok", "")
		decode[wire.ReleaseUpdatePreference](t, result(t, written))
		if err := f.adapter.Shutdown(); err != nil {
			t.Fatal(err)
		}
	})
}

// The core's close ends the channel itself, so a command that waits for the
// desktop answers, and an abandoned write is never reported as clean.
func TestShutdownWithAWriteOutIsNotClean(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("writeOnQuit"))
		written := f.start("release.update.onquit", deadlined(map[string]any{"enabled": true}))
		f.take(rules.WriteQuitPreference)
		closing := f.command("close")
		started := time.Now()
		if err := f.adapter.Shutdown(); err != errUnconfirmed {
			t.Fatal("reported", err)
		}
		if time.Since(started) != 0 {
			t.Fatal("waited for a desktop that is gone")
		}
		is(t, result(t, closing), "unknown", "update_close_unconfirmed")
		decode[wire.ReleaseUpdatePreference](t, result(t, written))
		// Again, and after it, the same.
		if err := f.adapter.Shutdown(); err != errUnconfirmed {
			t.Fatal("reported", err)
		}
		is(t, f.call("release.update.open", deadlined(map[string]any{"ports": ported()})), "unavailable", "update_unavailable")
	})
}

func TestShutdownWithADownloadOutOrQueuedIsClean(t *testing.T) {
	for _, taken := range []bool{true, false} {
		bubble(t, func(f *fixture) {
			f.opened(ported())
			f.offered()
			download := f.command("download")
			if taken {
				f.answer(rules.Publish, doneBody)
				f.take(rules.Transfer)
			}
			if err := f.adapter.Shutdown(); err != nil {
				t.Fatal(taken, err)
			}
			is(t, result(t, download), "ok", "")
			if f.poll() != nil {
				t.Fatal("an effect left a closed core")
			}
			synctest.Wait()
		})
	}
}

// Initialize still waits for the desktop when the core closes.
func TestShutdownDuringOpen(t *testing.T) {
	bubble(t, func(f *fixture) {
		open := f.start("release.update.open", deadlined(map[string]any{"ports": ported()}))
		if err := f.adapter.Shutdown(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(open) != 1 {
			t.Fatal("open still waits")
		}
	})
}
