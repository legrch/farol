package intent

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

func TestAdmitOrdersClaimTombstonesChatCaptureStoreAndCommit(t *testing.T) {
	w := newWorld(t)
	w.hooks["shared-admit"] = func() {
		tasks, turns := w.service.tasks, w.service.turns
		if !tasks["task"] || !turns["turn"] || !w.effects.held || w.state.held {
			t.Error("Chat asked before the IDs were consumed, or under the state gate")
		}
	}
	w.hooks["store-admit"] = func() {
		if p, ok := w.service.captured["admit"]; !ok || p.owner == nil || p.admission != nil {
			t.Error("Chat owner not captured before the Store")
		}
	}
	w.hooks["install"] = func() {
		if p := w.service.captured["admit"]; p.admission != nil || p.issuer != nil {
			t.Error("preview published ahead of its route")
		}
	}
	out, err := w.service.AdmitIntent(context.Background(), admitCommand("admit"))
	if err != nil {
		t.Fatal(err)
	}
	w.order(t, "known", "inactive", "id", "id", "status", "claim", "inactive", "shared-admit", "inactive", "current", "store-admit", "route", "status", "commit", "install")
	want := intent.Receipt{
		OwnerID:       "owner",
		SessionID:     "session",
		TaskID:        "task",
		TaskEpoch:     "1",
		ParticipantID: "id-1",
		TurnID:        "turn",
		Generation:    "1",
		OperationID:   "admit",
		StoreRevision: "5",
	}
	p, err := w.service.lookup(want)
	if out.Receipt != want || err != nil || p.admission == nil || p.issuer == nil || p.activation == nil || !w.active || w.poisoned != 0 {
		t.Fatal(out.Receipt, err, w.poisoned)
	}
	binding := intent.Binding{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         1,
		ParticipantID:     "id-1",
		TurnID:            "turn",
		OperationID:       "admit",
		TurnGeneration:    1,
	}
	if p.binding != binding || w.owner(t).digest != "digest" {
		t.Fatal(p.binding)
	}
}

// refusedAdmission reports whether err is the clean refusal of an admission
// that claimed nothing, with cause still reachable.
func refusedAdmission(err, cause error) bool {
	var coded *failure.Error
	return failure.Of(err) == failure.Refused && errors.As(err, &coded) && coded.Code() == "COMPUTER_ADMISSION_REFUSED" && (errors.Is(err, cause) || reflect.DeepEqual(errors.Unwrap(err), cause))
}

func TestAdmitRefusesBeforeItClaims(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	broken := errors.New("broken")
	type change func(*world, *AdmitIntentCommand, *context.Context)
	root := func(set func(*world)) change {
		return func(w *world, _ *AdmitIntentCommand, _ *context.Context) { set(w) }
	}
	command := func(set func(*AdmitIntentCommand)) change {
		return func(_ *world, c *AdmitIntentCommand, _ *context.Context) { set(c) }
	}
	for name, c := range map[string]struct {
		change change
		cause  error
	}{
		"no chat": {root(func(w *world) {
			service, err := New(w.dependencies())
			if err != nil {
				t.Fatal(err)
			}
			w.service = service
		}), workspace.Unavailable()},
		"retiring":          {root(func(w *world) { w.retiring = true }), workspace.Unavailable()},
		"no context":        {func(_ *world, _ *AdmitIntentCommand, ctx *context.Context) { *ctx = nil }, workspace.Unavailable()},
		"cancelled":         {func(_ *world, _ *AdmitIntentCommand, ctx *context.Context) { *ctx = cancelled }, workspace.Unavailable()},
		"withdrawing":       {root(func(w *world) { w.withdrawing = true }), workspace.Unavailable()},
		"unpublished":       {root(func(w *world) { w.unpublished = true }), workspace.Unavailable()},
		"other publication": {command(func(c *AdmitIntentCommand) { c.Publication.StoreRevision = "3" }), workspace.Unavailable()},
		"active":            {root(func(w *world) { w.active = true }), workspace.Unavailable()},
		"policy":            {command(func(c *AdmitIntentCommand) { c.WorkspaceIDs = []string{"other"} }), workspace.Unavailable()},
		"first id":          {root(func(w *world) { w.fail["id"] = broken }), broken},
		"second id": {root(func(w *world) {
			w.hooks["id"] = func() {
				if w.ids == 2 {
					w.fail["id"] = broken
				}
			}
		}), broken},
		// The Store's own failure is not passed on.
		"store":       {root(func(w *world) { w.fail["status"] = broken }), workspace.Unavailable()},
		"store moved": {root(func(w *world) { w.revision = 5 }), workspace.Unavailable()},
	} {
		w := newWorld(t)
		cmd, ctx := admitCommand("admit"), context.Background()
		c.change(w, &cmd, &ctx)
		out, err := w.service.AdmitIntent(ctx, cmd)
		if out != nil || !refusedAdmission(err, c.cause) {
			t.Fatal(name, err, failure.Of(err))
		}
		tasks, turns := w.service.tasks, w.service.turns
		if w.logged("claim") != 0 || w.logged("shared-admit") != 0 || w.logged("store-admit") != 0 || w.poisoned != 0 || len(tasks)+len(turns) != 0 {
			t.Fatal(name, "had an effect", w.log)
		}
	}
}

func TestAdmitKeepsTheGrantFailureAsTheRefusalsCause(t *testing.T) {
	w := newWorld(t)
	// The published approval expires while the Store is asked for its state.
	w.hooks["status"] = func() { w.now = w.now.Add(2 * time.Hour) }
	out, err := w.service.AdmitIntent(context.Background(), admitCommand("admit"))
	var grant *domain.AuthorityFailure
	if out != nil || !errors.As(err, &grant) || grant.Code != "AUTHORITY_EXPIRED" || !refusedAdmission(err, grant) || w.logged("claim") != 0 {
		t.Fatal(err, w.log)
	}
}

// A withdrawal that does not wait for the admission, up to the claim, is found
// before Chat is asked: nothing was sent, and the same Task and Turn are
// admitted afterwards.
func TestAdmitRefusesAWithdrawalFoundAtTheClaim(t *testing.T) {
	for _, at := range []string{"status", "claim"} {
		w := newWorld(t)
		w.hooks[at] = func() { w.fence++ }
		out, err := w.service.AdmitIntent(context.Background(), admitCommand("admit"))
		tasks, turns := w.service.tasks, w.service.turns
		if out != nil || !refusedAdmission(err, workspace.Unavailable()) || w.logged("shared-admit") != 0 || w.poisoned != 0 || len(tasks)+len(turns) != 0 {
			t.Fatal(at, err, w.log)
		}
		delete(w.hooks, at)
		w.fence = 7
		if _, err = w.service.AdmitIntent(context.Background(), admitCommand("again")); err != nil {
			t.Fatal(at, err)
		}
	}
}

// A root that bars the claim, as a pending withdrawal does, refuses before
// anything of the admission is kept.
func TestAdmitRefusedByABarredClaimConsumesNothing(t *testing.T) {
	w := newWorld(t)
	w.service.deps.ClaimAdmission = admitStub(func(string) (bool, error) { return false, nil })
	out, err := w.service.AdmitIntent(context.Background(), admitCommand("admit"))
	if out != nil || !refusedAdmission(err, workspace.Unavailable()) || w.logged("shared-admit") != 0 || w.logged("store-admit") != 0 || w.poisoned != 0 ||
		len(w.service.tasks)+len(w.service.turns) != 0 || len(w.service.captured) != 0 {
		t.Fatal(err, w.log)
	}
}

// The claim refuses an operation ID that was used before, so what became of
// that operation is not known here: its failure is passed on as it is.
func TestAdmitPassesAClaimFailureOnUnclassified(t *testing.T) {
	broken := errors.New("broken")
	w := newWorld(t)
	w.fail["claim"] = broken
	out, err := w.service.AdmitIntent(context.Background(), admitCommand("admit"))
	tasks, turns := w.service.tasks, w.service.turns
	if out != nil || err != broken || failure.Of(err) != failure.Unknown || w.logged("shared-admit") != 0 || w.poisoned != 0 || len(tasks)+len(turns) != 0 {
		t.Fatal(err, w.log)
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
		if out, err := w.service.AdmitIntent(context.Background(), cmd); out != nil || !refusedAdmission(err, workspace.Unavailable()) || w.logged("claim") != 0 {
			t.Fatal(reuse, err, w.log)
		}
	}
}

// Every failure after Chat was asked is unknown, never a refusal, and closes the root; the IDs
// stay consumed and nothing usable is published.
func TestAdmitFailuresAfterChatStayUnknown(t *testing.T) {
	broken := errors.New("failure")
	type change func(*world, context.CancelFunc)
	fail := func(at string) change {
		return func(w *world, _ context.CancelFunc) { w.fail[at] = broken }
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
		out, err := w.service.AdmitIntent(ctx, admitCommand("admit"))
		stop()
		if out != nil || outcome(err) != c.want || failure.Of(err) == failure.Refused {
			t.Fatal(name, err)
		}
		// The commit owns its own crossed outcome.
		if (w.poisoned == 0) != (name == "commit refused" || name == "commit over fence") {
			t.Fatal(name, "poison", w.poisoned)
		}
		tasks, turns := w.service.tasks, w.service.turns
		p, captured := w.service.captured["admit"]
		if !tasks["task"] || !turns["turn"] || captured != c.captured || captured && (p.owner == nil || p.admission != nil || p.issuer != nil || p.activation != nil) || w.logged("install") != 0 {
			t.Fatal(name, captured, w.log)
		}
	}
}
