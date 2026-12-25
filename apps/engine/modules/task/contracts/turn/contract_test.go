package turn

import (
	"context"
	"errors"
	"fmt"
	"testing"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

var ctx = context.Background()

// scripted answers every command with one error, or with what a success would
// carry, and records the command.
type scripted struct {
	err   error
	tasks []owner.Task
	task  *owner.Task
	seen  []any
}

func (s *scripted) note(command any) error { s.seen = append(s.seen, command); return s.err }

func (s *scripted) Read(_ context.Context, query owner.ReadQuery) (*owner.ReadResult, error) {
	if err := s.note(query); err != nil {
		return nil, err
	}
	return &owner.ReadResult{State: owner.State{Tasks: s.tasks}}, nil
}
func (s *scripted) Admit(_ context.Context, cmd owner.AdmitCommand) (*owner.AdmitResult, error) {
	if err := s.note(cmd); err != nil {
		return nil, err
	}
	return &owner.AdmitResult{Change: owner.Change{Task: s.task}}, nil
}
func (s *scripted) Begin(_ context.Context, cmd owner.BeginCommand) (*owner.BeginResult, error) {
	return &owner.BeginResult{}, s.note(cmd)
}
func (s *scripted) Launch(_ context.Context, cmd owner.LaunchCommand) (*owner.LaunchResult, error) {
	return &owner.LaunchResult{}, s.note(cmd)
}
func (s *scripted) Settle(_ context.Context, cmd owner.SettleCommand) (*owner.SettleResult, error) {
	return &owner.SettleResult{}, s.note(cmd)
}
func (s *scripted) Cancel(_ context.Context, cmd owner.CancelCommand) (*owner.CancelResult, error) {
	if err := s.note(cmd); err != nil {
		return nil, err
	}
	return &owner.CancelResult{Ticket: "ticket"}, nil
}
func (s *scripted) Cancelled(_ context.Context, cmd owner.CancelledCommand) (*owner.CancelledResult, error) {
	return &owner.CancelledResult{}, s.note(cmd)
}

func live(id, admission string) owner.Task {
	task := owner.Task{}
	task.ID, task.TurnID = id, admission
	return task
}

func TestCommandsReachTheOwnerWithItsOwnTypes(t *testing.T) {
	admitted := live("thread", "made")
	s := &scripted{tasks: []owner.Task{live("other", "one"), live("thread", "two")}, task: &admitted}
	c := New(s)
	ref := Ref{Thread: "thread", Admission: "two", Epoch: 3}
	found, err := c.Find(ctx, "thread")
	if found != "two" || err != nil {
		t.Fatal(found, err)
	}
	if none, err := c.Find(ctx, "absent"); none != "" || err != nil {
		t.Fatal(none, err)
	}
	if made, err := c.Admit(ctx, "thread", 3); made != "made" || err != nil {
		t.Fatal(made, err)
	}
	ticket, cancelErr := c.Cancel(ctx, ref)
	if err := errors.Join(c.Begin(ctx, ref), c.Launch(ctx, ref), c.Settle(ctx, ref, Completed), cancelErr,
		c.Cancelled(ctx, ticket, 4, Cancelled)); err != nil {
		t.Fatal(err)
	}
	want := []any{
		owner.ReadQuery{}, owner.ReadQuery{},
		owner.AdmitCommand{Origin: owner.FromThread, Thread: "thread", Epoch: 3},
		owner.CancelCommand{ID: "thread", TurnID: "two", Epoch: 3},
		owner.BeginCommand{ID: "thread", TurnID: "two", Epoch: 3},
		owner.LaunchCommand{ID: "thread", TurnID: "two", Epoch: 3},
		owner.SettleCommand{ID: "thread", TurnID: "two", Epoch: 3, Result: registry.TurnCompleted},
		owner.CancelledCommand{Ticket: "ticket", Epoch: 4, Result: registry.CancelConfirmed},
	}
	if fmt.Sprintf("%#v", s.seen) != fmt.Sprintf("%#v", want) {
		t.Fatalf("%#v", s.seen)
	}
}

func TestAnAdmissionWithoutItsTaskIsNotProven(t *testing.T) {
	var failed *Failure
	if _, err := New(&scripted{}).Admit(ctx, "thread", 1); !errors.As(err, &failed) || !failed.Unproven {
		t.Fatal(err)
	}
}

// Every refusal the owner has wrote nothing; only an unconfirmed save and what
// nobody named may have written.
func TestEveryOwnerErrorIsClassified(t *testing.T) {
	for _, row := range []struct {
		err      error
		code     string
		unproven bool
	}{
		{owner.ErrUnavailable, "TASK_STATE_UNAVAILABLE", false},
		{owner.ErrUnready, "TASK_STATE_UNAVAILABLE", false},
		{owner.ErrExcluded, "TASK_ROUTE_UNAVAILABLE", false},
		{owner.ErrIdentity, "TASK_IDENTITY_INVALID", false},
		{owner.ErrDraining, "TASK_OPERATION_IN_PROGRESS", false},
		{owner.ErrUnconfirmed, "TASK_STATE_UNCONFIRMED", true},
		{registry.ErrCapacity, "TASK_CAPACITY_REACHED", false},
		{registry.ErrDuplicate, "TASK_ROUTE_UNAVAILABLE", false},
		{registry.ErrMissing, "TASK_NOT_FOUND", false},
		{registry.ErrIdle, "TASK_NOT_RUNNING", false},
		{registry.ErrStale, "TASK_TURN_STALE", false},
		{registry.ErrValue, "TASK_COMMAND_INVALID", false},
		{registry.ErrRevision, "TASK_STATE_UNAVAILABLE", false},
		{registry.ErrBusy, "AGENT_ALREADY_RUNNING", false},
		{registry.ErrUnresolved, "AGENT_ASSIGNMENT_OUTCOME_UNKNOWN", false},
		{registry.ErrOccupied, "LIVE_TASK_REGISTRY_NOT_EMPTY", false},
		{errors.New("unnamed"), "", true},
		{context.DeadlineExceeded, "", true},
	} {
		c := New(&scripted{err: row.err})
		_, findErr := c.Find(ctx, "thread")
		_, admitErr := c.Admit(ctx, "thread", 1)
		_, cancelErr := c.Cancel(ctx, Ref{})
		for name, err := range map[string]error{
			"find": findErr, "admit": admitErr, "cancel": cancelErr, "begin": c.Begin(ctx, Ref{}),
			"launch": c.Launch(ctx, Ref{}), "settle": c.Settle(ctx, Ref{}, Unknown), "cancelled": c.Cancelled(ctx, "t", 1, Unknown),
		} {
			var failed *Failure
			if !errors.As(err, &failed) || failed.Code != row.code || failed.Unproven != row.unproven || failed.Error() == "" {
				t.Fatal(row.err, name, err)
			}
		}
	}
}
