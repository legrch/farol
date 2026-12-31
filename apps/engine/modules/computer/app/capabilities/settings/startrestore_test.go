package settings

import (
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Forgetting the chosen Codex takes something away like any other reduction,
// though no comparison of approvals shows it.
func TestAForgottenCodexThatIsNotSavedStaysHeld(t *testing.T) {
	forget := clearCodex
	for name, fail := range map[string]func(*Capability, *world){
		"a failed save": func(_ *Capability, w *world) { w.save = errPort },
		"a writer lost during the change": func(s *Capability, w *world) {
			w.on = map[string]func(){"withdraw": s.lose}
		},
	} {
		s, w := open(t, chosenCodex(t))
		w.moved = true
		fail(s, w)
		if got := owned(t, s, forget); got.Status == Done || !got.Withheld {
			t.Fatal(name, got.Status, got.Code, got.Withheld)
		}
		w.save, w.asked = nil, nil
		if _ = s.Publish(t.Context(), Left{}); w.served {
			t.Fatal(name, "served with the Codex that was to be forgotten")
		}
	}
	next, w := open(t, chosenCodex(t))
	inherit(t, next, []settings.Change{settings.ClearHost}, false)
	if got := next.Publish(t.Context(), Left{}); got.Status != Refused || !got.Withheld || w.served {
		t.Fatal("served by the next engine", got)
	}
	if got := owned(t, next, forget); got.Status != Done || got.Withheld || !w.served {
		t.Fatal("the same change again", got.Status, got.Code, got.Withheld, w.served)
	}
}

func start(t *testing.T, s *Capability) {
	t.Helper()
	s.StartRestore(t.Context())
}

// Asking while one is under way starts no second: it would reach the volume.
func TestOneRestoreRunsBesideItsCallers(t *testing.T) {
	s, w, reading, let := held(t)
	start(t, s)
	ends(t, "the reading", reading)
	w.on = map[string]func(){"load": func() { t.Error("a second restore reads") }}
	start(t, s)
	time.Sleep(20 * time.Millisecond)
	w.on = nil
	close(let)
	// Joined, then asked: nothing of it runs any more.
	for deadline := time.Now().Add(5 * time.Second); s.owes(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not published")
		}
	}
	ends(t, "the restore", stop(t, s))
	if w.order() != "withdraw publish" || !w.served {
		t.Fatal("not published once")
	}
}
