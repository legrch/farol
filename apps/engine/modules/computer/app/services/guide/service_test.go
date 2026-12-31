package guide

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
)

// Synthetic document owner. No native folder or connector is touched.
type fixture struct {
	*Service
	d                *document.Object
	req              access.Request
	calls            []string
	stops, confirmed uint64
	owed, added      bool
	returning        *permission
	before           func(access.Step)
	read             func()
	fail, status     string
}

const runtimePath = "connectors.secureMcp.runtime"

func setup(t *testing.T) *fixture {
	t.Helper()
	v, err := document.Decode([]byte(`{
  "revision": 1,
  "computer": {
    "computerId": "mac",
    "generation": 1,
    "commands": "none",
    "workspaces": [
      {
        "workspaceId": "one",
        "root": "/one",
        "access": "read",
        "rootIdentity": {
          "device": "1",
          "inode": "2"
        },
        "excludedPaths": []
      },
      {
        "workspaceId": "two",
        "root": "/two",
        "access": "read",
        "rootIdentity": {
          "device": "1",
          "inode": "3"
        },
        "excludedPaths": []
      }
    ]
  },
  "connectors": {
    "secureMcp": {
      "generation": 1,
      "credential": "stored",
      "tunnelId": "t",
      "tunnelClient": {
        "executableSha256": "sha"
      },
      "runtime": {
        "state": "ready",
        "runtimeGeneration": "old",
        "computerGeneration": 1,
        "connectorGeneration": 1,
        "buildId": "build"
      }
    }
  },
  "setup": {
    "computer": {
      "reachable": "reachable",
      "outcomeUnknown": false
    },
    "connect": {
      "outcomeUnknown": false
    }
  },
  "nativeHosts": {
    "generation": 1,
    "taskRoute": null
  }
}`))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{d: v.(*document.Object), req: access.Request{OperationID: "first", WorkspaceID: "one", Generation: 1, ConnectorGeneration: 1, Credential: "stored", TunnelID: "t", ExecutableSHA256: "sha", BuildID: "build", FolderIDs: []string{"two", "one"}, Access: "write", FilePolicy: "approved-roots-v1", Commands: "workspace", PreviousCommands: "none", CommandGeneration: new(uint64(0))}}
	f.Service = New(Deps{Settings: f, Authority: f, Connection: f, Resume: f, Folder: f, BuildID: "build", NewID: func() string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", len(f.calls)+1) }})
	return f
}

func (f *fixture) NewlyAdded(id string, generation uint64) bool {
	if !f.added || id != "one" || generation != 1 {
		return false
	}
	f.added = false
	return true
}

func (f *fixture) withResume() {
	f.returning = &permission{}
	f.deps.Resume = f.returning
}

// permission answers for the owner of the resume: one start for each live
// connector that a change ended, and none once the owner stopped it.
type permission struct{ owed, stopped bool }

func (p *permission) Ended(live bool) { p.owed = p.owed || live }

func (p *permission) Stop(context.Context) error {
	p.stopped = true
	return nil
}

func (p *permission) OwesGuide() bool { return p.owed && !p.stopped }

func (p *permission) GivesBack() domain.ConnectorRefusal {
	if !p.OwesGuide() {
		return domain.ErrConnectorStart
	}
	p.owed = false
	return ""
}

func (f *fixture) OwnerStops() uint64     { return f.stops }
func (f *fixture) ConfirmedStops() uint64 { return f.confirmed }
func (f *fixture) OwesGuide() bool        { return f.owed }

// Record is no part of the guide, which only reads.
func (f *fixture) Record(context.Context, request.Change) connector.Recorded {
	panic("the guide records nothing")
}
func (f *fixture) Current(context.Context) *document.Object {
	if f.read != nil {
		f.read()
	}
	return f.d
}

func (f *fixture) StopGuide(ctx context.Context) capability.GuideOutcome {
	answer := f.ApplyGuide(ctx, access.Step{Kind: "stop"})
	answer.StopNumber = f.stops
	if f.returning != nil && answer.Status == "done" {
		f.returning.Ended(true)
	}
	return answer
}

func (f *fixture) StartGuide(ctx context.Context, n uint64) capability.GuideOutcome {
	if n != f.stops || f.returning != nil && f.returning.GivesBack() != "" {
		return capability.GuideOutcome{Status: "refused"}
	}
	return f.ApplyGuide(ctx, access.Step{Kind: "start"})
}

func (f *fixture) Check(ctx context.Context, c capability.FolderCheckCommand) (*capability.FolderCheckResult, error) {
	got := f.ApplyGuide(ctx, access.Step{Kind: "check", WorkspaceID: c.WorkspaceID, CheckID: c.CheckID, Generation: c.Generation})
	status := map[string]connector.RecordStatus{"done": connector.RecordDone, "failed": connector.RecordDone, "refused": connector.RecordRefused}[got.Status]
	if status == 0 {
		status = connector.RecordUnknown
	}
	return &capability.FolderCheckResult{Outcome: connector.Outcome{Status: status, Code: got.Code}}, nil
}

func (f *fixture) ApplyGuide(_ context.Context, s access.Step) capability.GuideOutcome {
	if f.before != nil {
		f.before(s)
	}
	f.calls = append(f.calls, s.Kind)
	if f.fail == s.Kind && f.status != "unknown" {
		return capability.GuideOutcome{Status: f.status, Code: "denied"}
	}
	if s.Revision != nil && *s.Revision != f.d.Count("revision") {
		return capability.GuideOutcome{Status: "refused", Code: "WORKSPACE_ROOT_CHANGED"}
	}
	list := f.d.List("computer.workspaces")
	i := 0
	for j, m := range list {
		if m.(*document.Object).Text("workspaceId") == s.WorkspaceID {
			i = j
		}
	}
	w := list[i].(*document.Object)
	g := float64(f.d.Count("computer.generation"))
	switch s.Kind {
	case "stop":
		f.d = f.d.With(runtimePath, nil)
		f.owed = true
	case "start":
		f.d = f.d.With(runtimePath, document.New().With("state", "ready").With("runtimeGeneration", "new").With("computerGeneration", g).With("connectorGeneration", 1.0).With("buildId", "build"))
	case "access":
		w = w.With("access", s.Value).With("gitHistoryApproved", false)
		g++
	case "policy":
		f.d = f.d.With("computer.filePolicy", s.Value)
		g++
	case "commands":
		if s.Generation == nil {
			f.d = f.d.With("computer.commandGeneration", f.d.Count("computer.commandGeneration")+1)
		}
		if f.d.Text("computer.commands") == s.Value {
			break
		}
		f.d = f.d.With("computer.commands", s.Value)
		g++
		for j, m := range list {
			list[j] = m.(*document.Object).With("gitHistoryApproved", false)
		}
		w = list[i].(*document.Object)
	case "git":
		w = w.With("gitHistoryApproved", s.Value == "true")
		g++
	case "check", "verify":
		w = w.With("accessCheck", document.New().With("checkId", s.CheckID).With("buildId", "build").With("computerGeneration", g).With("rootIdentity", w.At("rootIdentity")))
		if s.Kind == "verify" {
			f.d = f.d.With("setup.computer.verified", document.New().With("workspaceId", s.WorkspaceID).With("configRevision", g).With("buildId", "build"))
		}
	}
	list[i] = w
	f.d = f.d.With("computer.workspaces", list).With("computer.generation", g)
	if f.fail == s.Kind {
		return capability.GuideOutcome{Status: "unknown", Code: "lost"}
	}
	return capability.GuideOutcome{Status: "done"}
}

func (f *fixture) ask() string {
	a, _ := f.Guide(context.Background(), GuideCommand{Request: f.req})
	return a.State
}

func (f *fixture) wait(t *testing.T) access.Answer {
	t.Helper()
	f.lock()
	r := f.results[f.req.OperationID]
	f.unlock()
	if r == nil {
		t.Fatal("not admitted")
	}
	select {
	case <-r.done:
	case <-time.After(3 * time.Second):
		t.Fatal("run blocked")
	}
	a, _ := f.Observe(context.Background(), ObserveQuery{OperationID: f.req.OperationID})
	return a.Answer
}
