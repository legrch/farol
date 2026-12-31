package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestSourceOnlyUnsupportedControlsDoNotLaunch(t *testing.T) {
	c, f := newFixture(t)
	d := dispatch(c.selection, "unsupported")
	for _, method := range []task.Action{task.Continue, task.Cancel} {
		var r task.Receipt
		var err error
		switch method {
		case task.Continue:
			r, err = c.Continue(context.Background(), d, nil)
		case task.Cancel:
			r, err = c.Cancel(context.Background(), d, nil)
		}
		if !errors.Is(err, domain.ErrUnsupported) || r.State != task.Rejected {
			t.Fatalf("%s: %+v %v", method, r, err)
		}
	}
	if f.launches.Load() != 0 || f.checks.Load() != 0 {
		t.Fatal("unsupported control reached boundary")
	}
}

// journaledTask opens one task journal for the client and returns each new turn
// over it, beside the journal itself.
func journaledTask(t *testing.T, c *Client) (func(epoch uint64, codexTurn string) (capability.HandoffTurn, *admission.Route), *taskrepo.Filesystem) {
	t.Helper()
	// Its tasks have no Chat parent: they are handed off ones.
	c.message = messageQualification(c.selection)
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	identity := info.Sys().(*syscall.Stat_t)
	journal, err := taskrepo.OpenFilesystem(taskrepo.FilesystemRoot{ProfileID: c.selection.Binding.ProfileID, Path: directory, Device: uint64(identity.Dev), Inode: identity.Ino})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close() })
	owner, err := admission.New(journal, "task-exact", &atomic.Pointer[task.Standing]{})
	if err != nil {
		t.Fatal(err)
	}
	authority := &eventAuthority{binding: c.selection.Binding}
	c.recheck = authority.Recheck
	return func(epoch uint64, codexTurn string) (capability.HandoffTurn, *admission.Route) {
		t.Helper()
		route, err := owner.Select(task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: "task-exact", TaskEpoch: epoch, ParticipantID: "participant", TurnID: codexTurn})
		if err != nil {
			t.Fatal(err)
		}
		service, err := turns(t).Build(route, c, authority, true)
		if err != nil {
			t.Fatal(err)
		}
		return service, route
	}, journal
}

func journaledCreate(c *Client) capability.HandoffEffect {
	b := c.selection.Binding
	return capability.HandoffEffect{Action: task.Create, OperationID: "create", TaskID: "task-exact", Message: "bounded fixture", Selection: task.Selection{Provider: b.Provider, ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, ModelAlias: b.ModelAlias, Effort: b.Effort}}
}

// turns is what composition hands the lifetime.
func turns(t *testing.T) *turn.Capability {
	t.Helper()
	made, err := turn.New(provider.NewProgress, budget.New(time.Now, context.WithDeadline))
	if err != nil {
		t.Fatal(err)
	}
	return made
}

// observed stores what the provider says of a task's turn and returns the task.
func observed(ctx context.Context, journal interface {
	Read(context.Context, string) (*repo.Snapshot, error)
	Observe(context.Context, repo.ObserveParams) error
}, p interface {
	Observe(context.Context, task.Binding, task.Reference) (client.Observation, error)
}, id string) (task.Task, error) {
	before, err := journal.Read(ctx, id)
	if err != nil {
		return task.Task{}, err
	}
	current := before.Task
	if before.Pending != "" || current.Run().Lifecycle != task.Running {
		return current, nil
	}
	seen, err := p.Observe(ctx, current.Binding(), current.Reference())
	if err != nil {
		return task.Task{}, err
	}
	next, err := current.Observe(seen.Reference, seen.Lifecycle, seen.Result)
	if err != nil {
		return task.Task{}, err
	}
	return next, journal.Observe(ctx, repo.ObserveParams{Snapshot: *before, Task: next})
}
