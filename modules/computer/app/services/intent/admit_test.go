package intent_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
)

func TestAdmitOrdersClaimTombstonesChatCaptureStoreAndCommit(t *testing.T) {
	w := newWorld(t)
	fixture := intentsvc.FixtureOf(w.service)
	w.hooks["shared-admit"] = func() {
		tasks, turns := fixture.Consumed()
		if !tasks["task"] || !turns["turn"] || !w.effects.held || w.state.held {
			t.Error("Chat asked before the IDs were consumed, or under the state gate")
		}
	}
	w.hooks["store-admit"] = func() {
		if p, ok := fixture.Lookup("admit"); !ok || p.Owner() == nil || p.Admitted() {
			t.Error("Chat owner not captured before the Store")
		}
	}
	w.hooks["install"] = func() {
		if p, _ := fixture.Lookup("admit"); p.Admitted() || p.Routed() {
			t.Error("preview published ahead of its route")
		}
	}
	out, err := w.service.Admit(context.Background(), admitCommand("admit"))
	if err != nil {
		t.Fatal(err)
	}
	w.order(t, "known", "inactive", "id", "id", "status", "claim", "shared-admit", "inactive", "current", "store-admit", "route", "status", "commit", "install")
	want := peer.IntentReceipt{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "id-1", TurnID: "turn", Generation: "1", OperationID: "admit", StoreRevision: "5"}
	p, err := fixture.Captured(want)
	if out.Receipt != want || err != nil || !p.Admitted() || !p.Routed() || !p.Activated() || !w.active || w.poisoned != 0 {
		t.Fatal(out.Receipt, err, w.poisoned)
	}
	binding := peer.IntentBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "id-1", TurnID: "turn", OperationID: "admit", TurnGeneration: 1}
	if p.Binding() != binding || w.owner(t).digest != "digest" {
		t.Fatal(p.Binding())
	}
}

func TestAdmitRefusesBeforeItClaims(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, change := range map[string]func(*world, *intentsvc.AdmitCommand, *context.Context){
		"retiring":   func(w *world, _ *intentsvc.AdmitCommand, _ *context.Context) { w.retiring = true },
		"no context": func(_ *world, _ *intentsvc.AdmitCommand, ctx *context.Context) { *ctx = nil },
		"cancelled":  func(_ *world, _ *intentsvc.AdmitCommand, ctx *context.Context) { *ctx = cancelled },
		"invalid":    func(_ *world, c *intentsvc.AdmitCommand, _ *context.Context) { c.Invalid = true },
		"stale":      func(_ *world, c *intentsvc.AdmitCommand, _ *context.Context) { c.Publication.StoreRevision = "3" },
		"active":     func(w *world, _ *intentsvc.AdmitCommand, _ *context.Context) { w.active = true },
		"workspace": func(_ *world, c *intentsvc.AdmitCommand, _ *context.Context) {
			c.WorkspaceIDs = []string{"other"}
		},
		"store moved": func(w *world, _ *intentsvc.AdmitCommand, _ *context.Context) { w.revision = 5 },
		"store": func(w *world, _ *intentsvc.AdmitCommand, _ *context.Context) {
			w.fail["status"] = errors.New("status")
		},
		"id": func(w *world, _ *intentsvc.AdmitCommand, _ *context.Context) { w.fail["id"] = errors.New("id") },
		"claim": func(w *world, _ *intentsvc.AdmitCommand, _ *context.Context) {
			w.fail["claim"] = errors.New("claim")
		},
	} {
		w := newWorld(t)
		cmd, ctx := admitCommand("admit"), context.Background()
		change(w, &cmd, &ctx)
		out, err := w.service.Admit(ctx, cmd)
		tasks, turns := intentsvc.FixtureOf(w.service).Consumed()
		if out != nil || err == nil || w.logged("shared-admit") != 0 || w.poisoned != 0 || len(tasks)+len(turns) != 0 {
			t.Fatal(name, err, w.log)
		}
		if name != "claim" && w.logged("claim") != 0 {
			t.Fatal(name, "claimed")
		}
	}
}

func TestAdmitRefusesAConsumedTaskOrTurn(t *testing.T) {
	for _, reuse := range []string{"task", "turn"} {
		w, _ := admitted(t)
		w.active, w.revision = false, 4
		cmd := admitCommand("again")
		if reuse == "task" {
			cmd.TurnID = "fresh"
		} else {
			cmd.TaskID = "fresh"
		}
		if out, err := w.service.Admit(context.Background(), cmd); out != nil || !errors.Is(err, errUnavailable) || w.logged("claim") != 0 {
			t.Fatal(reuse, err, w.log)
		}
	}
}

// Every failure after Chat was asked is unknown and closes the root; the IDs
// stay consumed and nothing usable is published.
func TestAdmitFailuresAfterChatStayUnknown(t *testing.T) {
	failure := errors.New("failure")
	type change func(*world, context.CancelFunc)
	fail := func(at string) change {
		return func(w *world, _ context.CancelFunc) { w.fail[at] = failure }
	}
	cancel := func(at string) change {
		return func(w *world, stop context.CancelFunc) { w.hooks[at] = stop }
	}
	for name, c := range map[string]struct {
		change   change
		want     string
		captured bool
	}{
		"chat":              {fail("shared-admit"), "CHAT_ADMISSION_UNKNOWN", false},
		"chat cancelled":    {cancel("shared-admit"), "CHAT_ADMISSION_UNKNOWN", false},
		"chat withdrawn":    {func(w *world, _ context.CancelFunc) { w.hooks["shared-admit"] = func() { w.fence++ } }, "CHAT_ADMISSION_UNKNOWN", false},
		"current":           {fail("current"), "failure", true},
		"store":             {fail("store-admit"), "COMPUTER_ADMISSION_UNKNOWN", true},
		"store cancelled":   {cancel("store-admit"), "COMPUTER_ADMISSION_UNKNOWN", true},
		"route":             {fail("route"), "failure", true},
		"status moved":      {func(w *world, _ context.CancelFunc) { w.hooks["route"] = func() { w.revision++ } }, "COMPUTER_ADMISSION_UNKNOWN", true},
		"status cancelled":  {cancel("route"), "COMPUTER_ADMISSION_UNKNOWN", true},
		"commit refused":    {fail("commit"), "COMPUTER_ADMISSION_UNKNOWN", true},
		"commit over fence": {func(w *world, _ context.CancelFunc) { w.hooks["commit"] = func() { w.fence++ } }, "COMPUTER_ADMISSION_UNKNOWN", true},
	} {
		w := newWorld(t)
		ctx, stop := context.WithCancel(context.Background())
		c.change(w, stop)
		out, err := w.service.Admit(ctx, admitCommand("admit"))
		stop()
		if out != nil || outcome(err) != c.want {
			t.Fatal(name, err)
		}
		// The commit owns its own crossed outcome.
		if (w.poisoned == 0) != (name == "commit refused" || name == "commit over fence") {
			t.Fatal(name, "poison", w.poisoned)
		}
		tasks, turns := intentsvc.FixtureOf(w.service).Consumed()
		p, captured := intentsvc.FixtureOf(w.service).Lookup("admit")
		if !tasks["task"] || !turns["turn"] || captured != c.captured || captured && (p.Admitted() || p.Routed() || p.Activated()) || w.logged("install") != 0 {
			t.Fatal(name, captured, w.log)
		}
	}
}
