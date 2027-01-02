package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	turncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	systemclock "github.com/legrch/farol/pkg/clock"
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
func journaledTask(t *testing.T, c *Client) (func(epoch uint64, codexTurn string) (capabilityport.HandoffTurn, *admissioncap.Route), *taskrepo.Filesystem) {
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
	journal, err := taskrepo.OpenFilesystem(taskrepo.FilesystemRoot{
		ProfileID: c.selection.Binding.ProfileID,
		Path:      directory,
		Device:    uint64(identity.Dev),
		Inode:     identity.Ino,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close() })
	owner, err := admissioncap.New(journal, "task-exact", &taskrepo.Standing{})
	if err != nil {
		t.Fatal(err)
	}
	authority := &eventAuthority{binding: c.selection.Binding}
	c.recheck = authority.Recheck
	return func(epoch uint64, codexTurn string) (capabilityport.HandoffTurn, *admissioncap.Route) {
		t.Helper()
		route, err := owner.Select(task.CurrentBinding{
			OwnerID:       "owner",
			SessionID:     "session",
			TaskID:        "task-exact",
			TaskEpoch:     epoch,
			ParticipantID: "participant",
			TurnID:        codexTurn,
		})
		if err != nil {
			t.Fatal(err)
		}
		service, err := turns(t).Build(capabilityport.BuildParams{
			Route:     route,
			Over:      c,
			Authority: authority,
			Effects:   true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return service, route
	}, journal
}

func journaledCreate(c *Client) capabilityport.HandoffEffect {
	b := c.selection.Binding
	return capabilityport.HandoffEffect{
		Action:      task.Create,
		OperationID: "create",
		TaskID:      "task-exact",
		Message:     "bounded fixture",
		Selection: task.Selection{
			Provider:    b.Provider,
			ProjectID:   b.ProjectID,
			WorkspaceID: b.WorkspaceID,
			ModelAlias:  b.ModelAlias,
			Effort:      b.Effort,
		},
	}
}

// turns is what composition hands the lifetime.
func turns(t *testing.T) *turncap.Capability {
	t.Helper()
	made, err := turncap.New(providerclient.Client{}, budgetcap.New(time.Now, systemclock.System{}))
	if err != nil {
		t.Fatal(err)
	}
	return made
}

// observed stores what the provider says of a task's turn and returns the task.
func observed(ctx context.Context, journal interface {
	FindTask(context.Context, string) (*repoport.Snapshot, error)
	RecordObservation(context.Context, repoport.RecordObservationParams) error
}, p interface {
	Observe(context.Context, clientport.ObserveParams) (clientport.Observation, error)
}, id string) (task.Task, error) {
	before, err := journal.FindTask(ctx, id)
	if err != nil {
		return task.Task{}, err
	}
	current := before.Task
	if before.Pending != "" || current.Run().Lifecycle != task.Running {
		return current, nil
	}
	seen, err := p.Observe(ctx, clientport.ObserveParams{
		Binding: current.Binding(),
		At:      current.Reference(),
	})
	if err != nil {
		return task.Task{}, err
	}
	next, err := current.Observe(seen.Reference, seen.Lifecycle, seen.Result)
	if err != nil {
		return task.Task{}, err
	}
	return next, journal.RecordObservation(ctx, repoport.RecordObservationParams{
		Snapshot: *before,
		Task:     next,
	})
}

func TestSourceOnlyInvalidSelectionIsInert(t *testing.T) {
	for _, mode := range []string{"provider", "relative-executable", "hash", "socket-root", "protocol", "schema", "sandbox", "approval", "grant", "root", "missing-boundary", "missing-grant-check", "missing-clock"} {
		t.Run(mode, func(t *testing.T) {
			s := testSelection()
			f := &pipeFixture{selection: s}
			o := Options{
				Selection: s,
				Boundary:  f,
				Now:       time.Now,
				Recheck:   func(context.Context, task.Binding) error { return nil },
			}
			switch mode {
			case "provider":
				o.Selection.Binding.Provider = task.Claude
			case "relative-executable":
				o.Selection.ExecutablePath = "bin/codex"
			case "hash":
				o.Selection.ExecutableSHA256 = "not-a-digest"
			case "socket-root":
				o.Selection.SocketPath = "/"
			case "protocol":
				o.Selection.Protocol = "unknown"
			case "schema":
				o.Selection.SchemaSHA256 = ""
			case "sandbox":
				o.Selection.Sandbox = "danger-full-access"
			case "approval":
				o.Selection.ApprovalPolicy = "unknown"
			case "grant":
				o.Selection.ExpiresAt = o.Selection.GrantedAt
			case "root":
				o.Selection.Binding.Writer.Path = "/fixture/../other"
			case "missing-boundary":
				o.Boundary = nil
			case "missing-grant-check":
				o.Recheck = nil
			case "missing-clock":
				o.Now = nil
			}
			if _, err := New(o); !errors.Is(err, domain.ErrInvalid) {
				t.Fatal("invalid selection accepted")
			}
			if f.launches.Load() != 0 || f.checks.Load() != 0 {
				t.Fatal("invalid selection performed OS operations")
			}
		})
	}
}
