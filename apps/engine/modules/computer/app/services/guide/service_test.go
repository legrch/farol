package guide

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/resume"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

// Synthetic document owner. No native folder or connector is touched.
type fixture struct {
	*Service
	d                *document.Object
	req              access.Request
	calls            []string
	stops, confirmed uint64
	owed, added      bool
	returning        *resume.Connection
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
	f := &fixture{d: v.(*document.Object), req: access.Request{OperationID: "first", WorkspaceID: "one", Generation: 1, ConnectorGeneration: 1, Credential: "stored", TunnelID: "t", ExecutableSHA256: "sha", BuildID: "build", FolderIDs: []string{"two", "one"}, Access: "write", FilePolicy: "approved-roots-v1", Commands: "workspace"}}
	f.Service = New(Dependencies{Settings: f, Authority: f, Connection: f, Resume: f, Folder: f, BuildID: "build", NewID: func() string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", len(f.calls)+1) }})
	return f
}

func (f *fixture) NewlyAdded(id string, generation uint64) bool {
	if !f.added || id != "one" || generation != 1 {
		return false
	}
	f.added = false
	return true
}

func (f *fixture) withResume(t *testing.T) {
	owner := resume.New(resume.Dependencies{})
	t.Cleanup(func() { _, _ = owner.Close(context.Background(), resume.CloseCommand{}) })
	f.deps.Resume = resume.NewGuide(owner)
	f.returning = &resume.Connection{Owner: owner}
}

func (f *fixture) OwnerStops() uint64     { return f.stops }
func (f *fixture) ConfirmedStops() uint64 { return f.confirmed }
func (f *fixture) OwesGuide() bool        { return f.owed }
func (f *fixture) GuideDocument(context.Context) *document.Object {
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

func (f *fixture) CheckGuide(ctx context.Context, s access.Step) capability.GuideOutcome {
	return f.ApplyGuide(ctx, s)
}

func (f *fixture) ApplyGuide(_ context.Context, s access.Step) capability.GuideOutcome {
	if f.before != nil {
		f.before(s)
	}
	f.calls = append(f.calls, s.Kind)
	if f.fail == s.Kind && f.status != "unknown" {
		return capability.GuideOutcome{Status: f.status, Code: "denied"}
	}
	list := f.d.List("computer.workspaces")
	i := 0
	if s.WorkspaceID == "two" {
		i = 1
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

func TestRunsInSavedOrder(t *testing.T) {
	f := setup(t)
	if f.ask() != "running" {
		t.Fatal("not running")
	}
	a := f.wait(t)
	if a.State != "done" || !a.Reconnected || a.LeftStopped || fmt.Sprint(f.calls) != "[stop access policy commands verify git verify verify git check check start]" {
		t.Fatalf("%+v %v", a, f.calls)
	}
}

func TestStartAfterFolderChange(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		live, owed, refused, connected bool
		want                           string
	}{
		{"stopped", false, false, false, false, "[access verify check]"},
		{"configured", false, true, false, true, "[verify check start]"},
		{"owed-refused", false, true, true, false, "[verify check start]"},
		{"ready-refused", true, false, true, false, "[stop verify check start]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			f.req.FilePolicy, f.req.Commands, f.req.Access = "", "", ""
			if !tc.live {
				f.d = f.d.With(runtimePath, nil)
			}
			if !tc.owed && !tc.live {
				f.req.Access = "write"
			}
			f.owed = tc.owed
			if tc.owed {
				f.req.Continues, f.req.PreviousRuntime = "removal", "before"
			}
			if tc.refused {
				f.fail, f.status = "start", "refused"
			}
			f.ask()
			a := f.wait(t)
			if a.State != "done" || a.Reconnected != tc.connected || fmt.Sprint(f.calls) != tc.want {
				t.Fatal(a, f.calls)
			}
		})
	}
}

func TestFailedFolderKeepsTheSavedGrant(t *testing.T) {
	for _, kind := range []string{"verify", "check"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			f.req.Commands, f.req.FilePolicy = "", ""
			f.fail, f.status = kind, "refused"
			f.ask()
			a := f.wait(t)
			want, id := "[stop access verify]", "one"
			if kind == "check" {
				want, id = "[stop access verify check]", "two"
			}
			list := f.d.List("computer.workspaces")
			if a.State != "failed" || a.Step != kind || a.WorkspaceID != id || !a.LeftStopped || a.Reconnected ||
				fmt.Sprint(f.calls) != want || len(list) != 2 || list[0].(*document.Object).Text("access") != "write" {
				t.Fatal(a, f.calls)
			}
		})
	}
}

func TestOwnerDisconnectRefusesTheDispatchedStart(t *testing.T) {
	f := setup(t)
	f.before = func(s access.Step) {
		if s.Kind == "start" {
			f.stops++
			f.fail, f.status = "start", "refused"
		}
	}
	f.ask()
	a := f.wait(t)
	if f.stops != 1 || a.State != "done" || a.Step != "start" || a.Reconnected || a.LeftStopped {
		t.Fatal(a, f.calls)
	}
}

func TestClassifiedPause(t *testing.T) {
	for _, tc := range []struct {
		status, want string
	}{
		{"refused", "failed"},
		{"failed", "failed"},
		{"unknown", "unknown"},
		{"pending", "unknown"},
		{"", "unknown"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			f := setup(t)
			f.fail, f.status = "stop", tc.status
			f.ask()
			a := f.wait(t)
			if a.State != tc.want || a.Step != "stop" || fmt.Sprint(f.calls) != "[stop]" {
				t.Fatal(a, f.calls)
			}
		})
	}
}

func TestReadbackCannotRewriteALostAnswer(t *testing.T) {
	for _, field := range []string{"connectorGeneration", "runtimeGeneration"} {
		t.Run(field, func(t *testing.T) {
			f := setup(t)
			f.fail, f.status = "start", "unknown"
			f.ask()
			a := f.wait(t)
			if a.State != "unknown" || a.Step != "start" || a.Reconnected {
				t.Fatal(a, f.calls)
			}
			saved := f.d
			count := len(f.calls)
			f.d = saved.With(runtimePath+"."+field, "old")
			if field == "connectorGeneration" {
				f.d = saved.With(runtimePath+"."+field, 2.0)
			}
			for _, doc := range []*document.Object{f.d, saved} {
				f.d = doc
				if got := f.wait(t); got != a || len(f.calls) != count {
					t.Fatal(got, f.calls)
				}
			}
		})
	}
}

func TestCachedOrReplacedFolderCannotConfirmStop(t *testing.T) {
	f := setup(t)
	ready := f.d
	f.fail, f.status = "stop", "unknown"
	f.ask()
	if a := f.wait(t); a.State != "unknown" || a.Step != "stop" {
		t.Fatal(a)
	}
	list := f.d.List("computer.workspaces")
	list[0] = list[0].(*document.Object).With("rootIdentity.inode", "999")
	changed := f.d.With("computer.workspaces", list)
	for id, snapshot := range map[string]*document.Object{"cached": ready, "changed": changed} {
		f.d = snapshot
		f.req.OperationID = id
		if f.ask() != "unknown" || fmt.Sprint(f.calls) != "[stop]" {
			t.Fatal(id, f.calls)
		}
	}
}
