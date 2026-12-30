package intent

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

func TestSharedChatIsInstalledOnceBeforeTheFirstPreview(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	if err := Share(w.service, chatFake{w, "second"}); !errors.Is(err, errRoot) {
		t.Fatal("shared Chat replaced", err)
	}
	if err := Share(w.service, nil); !errors.Is(err, errRoot) {
		t.Fatal("missing Chat shared", err)
	}
	if err := Attach(w.service, nil); !errors.Is(err, errRoot) {
		t.Fatal("missing Chat attached", err)
	}
	if _, err := w.service.Admit(ctx, admitCommand("admit")); err != nil || w.logged("shared-admit") != 1 || w.logged("attached-admit") != 0 {
		t.Fatal("preview admitted outside the shared Chat", err, w.log)
	}
	late, err := New(w.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = late.Admit(ctx, admitCommand("admit")); !errors.Is(err, errRoot) {
		t.Fatal("admitted without Chat", err)
	}
	// An unshared Chat admits, but nothing can look its preview up, and it can
	// no longer be shared.
	w.unknown, w.active = false, false
	w.revision = 4
	if err = Attach(late, chatFake{w, "attached"}); err != nil {
		t.Fatal(err)
	}
	out, err := late.Admit(ctx, admitCommand("late"))
	if err != nil || w.logged("attached-admit") != 1 {
		t.Fatal(err, w.log)
	}
	if _, err = late.Withdraw(ctx, WithdrawCommand{OperationID: "w", Receipt: out.Receipt}); outcome(err) != "read_intent_unavailable" {
		t.Fatal(err)
	}
	if err = Share(late, chatFake{w, "shared"}); !errors.Is(err, errRoot) {
		t.Fatal("Chat shared after a preview", err)
	}
}

func TestPreviewIsSelectedOnlyByItsWholeReceipt(t *testing.T) {
	ctx := context.Background()
	w, receipt := admitted(t)
	changes := map[string]func(*intent.Receipt){
		"owner": func(r *intent.Receipt) { r.OwnerID = "other" }, "session": func(r *intent.Receipt) { r.SessionID = "other" },
		"task": func(r *intent.Receipt) { r.TaskID = "other" }, "epoch": func(r *intent.Receipt) { r.TaskEpoch = "2" },
		"participant": func(r *intent.Receipt) { r.ParticipantID = "other" }, "turn": func(r *intent.Receipt) { r.TurnID = "other" },
		"generation": func(r *intent.Receipt) { r.Generation = "2" }, "operation": func(r *intent.Receipt) { r.OperationID = "other" },
		"store": func(r *intent.Receipt) { r.StoreRevision = "99" },
	}
	for name, change := range changes {
		crossed := receipt
		change(&crossed)
		if _, err := w.service.Withdraw(ctx, WithdrawCommand{OperationID: "w", Receipt: crossed}); outcome(err) != "read_intent_not_owned" {
			t.Fatal(name, err)
		}
	}
	if w.logged("claim") != 0 {
		t.Fatal("unowned receipt claimed")
	}
	w.unknown = true
	if _, err := w.service.Withdraw(ctx, WithdrawCommand{OperationID: "w", Receipt: receipt}); outcome(err) != "read_intent_unavailable" {
		t.Fatal(err)
	}
	if !slices.Equal(w.log, nil) {
		t.Fatal("refused lookup reached a port", w.log)
	}
}
