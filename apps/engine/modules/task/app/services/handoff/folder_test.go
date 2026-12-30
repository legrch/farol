package handoff

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCreateSeesThatTheTaskBeforeHasEnded(t *testing.T) {
	e := start(t)
	e.created("first")
	if _, err := forCaller(e.Service, allowed).Create(context.Background(), creating("second")); !errors.Is(err, task.ErrBusy) || e.codex.sent() != 1 {
		t.Fatal("a second active task", err)
	}
	e.codex.end("first", task.Completed, "done")
	e.created("second")
}

// The folder is one, whatever the policy a worker was started under.
func TestCreateRefusesASecondWorkerInTheFolderUnderAnotherPolicy(t *testing.T) {
	e := start(t)
	e.created("first")
	chosen := e.grant.Selection.(selection)
	chosen.binding.ConfigDigest = strings.Repeat("b", 64)
	e.grant.Selection = chosen
	if _, err := forCaller(e.Service, allowed).Create(context.Background(), creating("second")); !errors.Is(err, task.ErrBusy) || e.codex.sent() != 1 || len(e.rows()) != 0 {
		t.Fatal(err)
	}
}

// The turnstile does not hold back a Chat. One that starts a task in the folder
// after it was found idle is seen by the journal, where the create is stored.
func TestCreateRefusesATaskThatAChatStartsMeanwhile(t *testing.T) {
	e := start(t)
	e.onHead = func() {
		i := task.Intent{OperationID: "chat", TaskID: "chat-task", Action: task.Create, Binding: e.grant.Selection.Binding(), Parent: task.Parent{ThreadID: "thread", TurnID: "turn"}, Digest: strings.Repeat("a", 64),
			Admission: task.AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: "chat-task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"}}
		if _, err := e.store.Admit(context.Background(), i, 0, task.Task{ID: i.TaskID, Binding: i.Binding, Parent: i.Parent, Admission: task.ExecutionAdmission{Binding: i.Admission, State: task.AdmissionActive}, Run: task.Run{Lifecycle: task.Unknown}}); err != nil {
			t.Error(err)
		}
	}
	out, err := forCaller(e.Service, allowed).Create(context.Background(), creating("op"))
	if !errors.Is(err, task.ErrBusy) || e.codex.sent() != 0 {
		t.Fatal("two workers in one folder", out, err)
	}
	if op, err := e.store.Lookup(context.Background(), "op"); op != nil || err != nil {
		t.Fatal("the refused create was stored", op, err)
	}
}
