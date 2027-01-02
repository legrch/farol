package prepared

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

const (
	one   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
)

var ctx = context.Background()

// unarmed is an alarm that never rings.
type unarmed struct{}

func (unarmed) Stop() bool { return true }

// effects records what the service did, in order, and fails where it is told to.
type effects struct {
	// The ledger's other methods are not the task's to ask.
	capabilityport.Ledger
	done []string
	// fail has the error a step answers.
	fail    map[string]error
	granted bool
	now     time.Time
	// The result and the conversation a finished task left.
	ended operation.Result
	left  *conversation.Shown
	// meanwhile runs inside the intent, before it answers.
	meanwhile func()
}

func (e *effects) step(name string) error {
	e.done = append(e.done, name)
	return e.fail[name]
}

func (e *effects) Prepare(context.Context, string, operation.Kind) (operation.Record, error) {
	return operation.Record{}, e.step("prepare")
}
func (e *effects) Discard(context.Context, string) (operation.Record, error) {
	return operation.Record{}, e.step("discard")
}
func (e *effects) Intent(context.Context, string) (operation.Record, bool, error) {
	if e.meanwhile != nil {
		e.meanwhile()
	}
	err := e.step("intent")
	return operation.Record{}, err == nil && e.granted, err
}

func (e *effects) Retain(_ context.Context, id string, result operation.Result, _ bool) (operation.Record, error) {
	e.ended = result
	return operation.Record{
		ID:        id,
		Kind:      operation.Attachment,
		Phase:     operation.Retained,
		Result:    result,
		HasResult: true,
	}, e.step("retain")
}

// keeper is the owner of the saved conversation.
type keeper struct {
	*effects
}

func (k keeper) Retain(_ context.Context, id string, outcome conversation.Outcome, page conversation.Shown) (conversation.Known, error) {
	k.left = &page
	return conversation.Known{
		State:      "retained",
		Continuity: conversation.View(outcome),
	}, k.step("keep " + id)
}

func (e *effects) Stage(_ context.Context, p repoport.StageParams) ([]task.File, error) {
	return []task.File{{
		Name:   "a.txt",
		MIME:   "text/plain",
		Bytes:  1,
		SHA256: "x",
		Path:   "/staging/" + p.ID + "/a.txt",
	}}, e.step("stage")
}
func (e *effects) Verify(context.Context, []task.File) error { return e.step("verify") }
func (e *effects) Remove(context.Context, string) error      { return e.step("remove") }
func (e *effects) Sweep(context.Context) error               { return e.step("sweep") }

func (e *effects) Now() time.Time                               { return e.now }
func (e *effects) After(time.Duration, func()) clientport.Alarm { return unarmed{} }
func (e *effects) Println(...any)                               {}

func started(t *testing.T) (*Capability, *effects) {
	t.Helper()
	e := &effects{
		fail:    map[string]error{},
		granted: true,
		now:     time.Now(),
	}
	s, err := New(Deps{
		Gate:   &sync.Mutex{},
		Ledger: e,
		Saved:  keeper{e},
		Files:  e,
		Clock:  e,
		Log:    e,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, e
}

func facts() task.Facts {
	return task.Facts{
		Build: "build",
		Settings: &task.Settings{
			Account:            "digest",
			AccountBuild:       "build",
			Generation:         "3",
			Verified:           "w",
			VerifiedGeneration: "3",
			Workspaces:         []task.Workspace{{ID: "w", Identified: true}},
		},
	}
}

// preview is what one preparation asks for.
type preview struct {
	ID        string
	Shown     string
	Kind      operation.Kind
	Workspace string
	Facts     task.Facts
	Paths     []string
}

// made is what a preparation answers.
type made struct {
	Until time.Time
	Files []task.File
}

func prepare(caller context.Context, s *Capability, p preview) (*made, error) {
	until, files, err := s.Prepare(caller, p.ID, p.Shown, p.Kind, p.Workspace, p.Facts, p.Paths)
	if err != nil {
		return nil, err
	}
	return &made{until, files}, nil
}

func attach(id string) preview {
	return preview{
		ID:    id,
		Kind:  operation.Attachment,
		Facts: facts(),
		Paths: []string{"/picked/a.txt"},
	}
}

func readonly(id string) preview {
	return preview{
		ID:        id,
		Kind:      operation.Readonly,
		Workspace: "w",
		Facts:     facts(),
	}
}

func prepared(t *testing.T, s *Capability, cmd preview) {
	t.Helper()
	if _, err := prepare(ctx, s, cmd); err != nil {
		t.Fatal(err)
	}
}

func did(t *testing.T, e *effects, want ...string) {
	t.Helper()
	if !slices.Equal(e.done, want) {
		t.Fatal(e.done, "not", want)
	}
	e.done = nil
}

var (
	refusedStep = failure.New(failure.Refused, "CHATGPT_TASK_PROMOTION_PENDING")
	unknownStep = failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED")
)

func TestEveryPortIsNeededAndNoneIsCalled(t *testing.T) {
	if _, err := New(Deps{}); !errors.Is(err, errDependencies) {
		t.Fatal(err)
	}
	_, e := started(t)
	did(t, e)
}

func TestACallerThatLeftChangesNothing(t *testing.T) {
	s, e := started(t)
	left, leave := context.WithCancel(ctx)
	leave()
	if _, err := prepare(left, s, attach(one)); err != ErrUnavailable {
		t.Fatal(err)
	}
	did(t, e)
	// The gate was given back.
	prepared(t, s, attach(one))
}
