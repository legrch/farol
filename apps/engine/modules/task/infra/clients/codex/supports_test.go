package codex

import (
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestRestrictedSelectionDoesNotLaunch(t *testing.T) {
	for _, sandbox := range []string{"read-only", "workspace-write"} {
		c, f := newFixture(t)
		c.selection.FullShell, c.selection.Sandbox = false, sandbox
		f.selection = c.selection
		c.followup = followupQualification(c.selection)
		c.message = messageQualification(c.selection)
		ctx := context.Background()
		if caps, err := c.Supports(ctx, c.selection.Binding); err != domain.ErrUnsupported || caps != (task.Capabilities{}) {
			t.Fatal(caps, err)
		}
		create := dispatch(c.selection, "create")
		follow := followupDispatch(c.selection, "continue")
		message := followupDispatch(c.selection, "steer")
		message.Intent.Action = task.Message
		for _, request := range []clientport.Dispatch{create, follow, message} {
			r, _ := c.Dispatch(ctx, request, func(task.Reference) error { t.Fatal("unexpected progress"); return nil })
			if r.State != task.Rejected || r.Code != "TASK_CONTROL_NOT_QUALIFIED" || f.launches.Load() != 0 || f.checks.Load() != 0 {
				t.Fatal(sandbox, request.Intent.Action, r, f.launches.Load(), f.checks.Load())
			}
		}
	}
}

func TestSupportsNamesEachFailedCheck(t *testing.T) {
	for _, tc := range []struct {
		stage string
		code  string
	}{
		{"identity", "CODEX_SELECTION_CHANGED"},
		{"connection", "CODEX_CONNECTION_UNAVAILABLE"},
		{"model/list", "CODEX_MODELS_UNREADABLE"},
		{"project/list", "CODEX_PROJECTS_UNREADABLE"},
		{"account", "CODEX_ACCOUNT_CHANGED"},
		{"lost", "CODEX_CONNECTION_UNAVAILABLE"},
		{"selection", "CODEX_SELECTION_CHANGED"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			c, f := newFixture(t)
			f.valid.Store(tc.stage != "identity")
			f.launchError = tc.stage == "connection"
			f.handle = func(q fixtureRequest) (any, bool) {
				if q.method == tc.stage {
					return map[string]any{}, false
				}
				if q.method == "project/list" {
					switch tc.stage {
					case "account":
						c.connection.epoch.Add(1)
					case "lost":
						c.connection.lost.Store(true)
					case "selection":
						f.valid.Store(false)
					}
				}
				return f.response(q)
			}
			caps, err := c.Supports(context.Background(), c.selection.Binding)
			var failure *domain.CodexFailure
			if caps != (task.Capabilities{}) || !errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrUnknown) || !errors.As(err, &failure) || failure.Code != tc.code {
				t.Fatal(caps, err)
			}
		})
	}
}
