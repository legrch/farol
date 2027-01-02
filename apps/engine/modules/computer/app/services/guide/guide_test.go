package guide

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestFullChoiceUsesOnlyTheScopeShown(t *testing.T) {
	for _, state := range []string{"refused", "changed", "done"} {
		t.Run(state, func(t *testing.T) {
			f := setup(t)
			f.req.Access, f.req.FilePolicy, f.req.Commands = "", "", "full"
			switch state {
			case "refused":
				f.req.Continues = "invalid"
			case "changed":
				f.req.ConnectorGeneration++
			}
			before := f.d
			got := f.ask()
			if state == "done" {
				if got != "running" || f.wait(t).State != "done" || f.d.Text("computer.commands") != "full" || !slices.Equal(f.calls, []string{"stop", "commands", "verify", "check", "start"}) {
					t.Fatal(got, f.calls)
				}
			} else if got != state || len(f.calls) != 0 || !document.Same(before, f.d) {
				t.Fatal(got, f.calls)
			}
		})
	}
}

func TestFullCommit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state string
		saved string
		calls string
	}{
		{"unbound", "done", "full", "[stop commands verify start]"},
		{"refusal", "refused", "none", "[stop commands]"},
		{"moved", "changed", "none", "[stop]"},
		{"writer", "refused", "none", "[stop commands]"},
		{"lost", "unknown", "full", "[stop commands]"},
		{"later", "done", "full", "[stop commands]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			f.req.Access, f.req.FilePolicy, f.req.Commands = "", "", "full"
			list := f.d.List("computer.workspaces")
			list[1] = list[1].(*document.Object).Without("rootIdentity")
			f.d = f.d.With("computer.workspaces", list)
			f.fail, f.status = "check", "refused"
			switch tc.name {
			case "refusal":
				f.fail = "commands"
			case "writer":
				f.before = func(s access.Step) {
					if s.Kind == "commands" {
						f.d = f.d.With("connectors.secureMcp.generation", 2.0).With("revision", 2.0)
					}
				}
			case "lost":
				f.fail, f.status = "commands", "unknown"
			case "moved", "later":
				f.read = func() {
					if len(f.calls) == 1 && tc.name == "moved" || len(f.calls) == 2 && tc.name == "later" {
						f.d = f.d.With("connectors.secureMcp.generation", 2.0).With("revision", 2.0)
					}
				}
			}
			f.ask()
			a := f.wait(t)
			state, err := settings.Read(f.d)
			if err != nil {
				t.Fatal(err)
			}
			grant := approval.Derive(state.Computer, state.Step, time.Time{}).Approval
			if a.Saved != (tc.state == "done") || a.State != tc.state || string(state.Computer.Commands) != tc.saved || string(grant.Commands) != tc.saved ||
				slices.Contains(grant.Capabilities, authority.Shell) != (tc.saved == "full") ||
				len(grant.Workspaces) != 1 || grant.Workspaces[0].GitHistoryApproved || fmt.Sprint(f.calls) != tc.calls {
				t.Fatal(a, f.calls, state.Computer.Commands, grant)
			}
		})
	}
}

func TestConsentAndRepeatedID(t *testing.T) {
	f := setup(t)
	f.req.Generation++
	if f.ask() != "changed" || len(f.calls) > 0 || f.ask() != "refused" {
		t.Fatal(f.calls)
	}
}

func TestOnlyAConfirmedOwnerStopReleasesALostStop(t *testing.T) {
	f := setup(t)
	f.fail, f.status = "stop", "unknown"
	f.ask()
	if a := f.wait(t); a.State != "unknown" || a.Step != "stop" {
		t.Fatal(a)
	}
	f.req.OperationID = "second"
	f.stops++
	if f.ask() != "unknown" || len(f.calls) != 1 {
		t.Fatal(f.calls)
	}
	f.confirmed = f.stops
	f.req.OperationID = "third"
	if f.ask() != "running" {
		t.Fatal("confirmed stop held")
	}
	if err := f.CloseGuide(context.Background(), CloseGuideCommand{}); err != nil {
		t.Fatal(err)
	}
}

func TestUnsettledAdmission(t *testing.T) {
	for _, missing := range []bool{false, true} {
		f := setup(t)
		saved := f.d
		f.d = f.d.With("setup.connect.outcomeUnknown", true)
		if missing {
			f.d = nil
		}
		if f.ask() != "unknown" || len(f.calls) != 0 {
			t.Fatal(missing, f.calls)
		}
		f.d = saved
		f.req.OperationID = "fresh"
		if f.ask() != "running" || f.wait(t).State != "done" {
			t.Fatal(f.calls)
		}
	}
}

func TestOnlyAnAdmittedAdditionConsumesThePick(t *testing.T) {
	f := setup(t)
	f.req.Access, f.req.Commands, f.req.FilePolicy = "", "", ""
	f.added = true
	list := f.d.List("computer.workspaces")
	list[1] = list[1].(*document.Object).With("gitHistoryApproved", true)
	f.d = f.d.With(runtimePath, nil).With("computer.workspaces", list).With("computer.commands", "workspace").With("computer.filePolicy", "approved-roots-v1")
	f.ask()
	if a := f.wait(t); a.State != "done" || !f.added || slices.Contains(f.calls, "git") {
		t.Fatal(a, f.calls)
	}
	f.req.OperationID, f.req.Continues = "invalid", "other"
	if f.ask() != "refused" || !f.added {
		t.Fatal("invalid continuation")
	}
	f.req.OperationID, f.req.Continues = "stale", "addition"
	f.req.BuildID = "other"
	if f.ask() != "changed" || !f.added {
		t.Fatal("spent before admission")
	}
	f.req.OperationID, f.req.BuildID = "valid", "build"
	f.ask()
	if a := f.wait(t); a.State != "done" || f.added || !slices.Contains(f.calls, "git") {
		t.Fatal(a, f.calls)
	}
	// Without its addition the folder is only checked.
	f.d = f.d.With("computer.workspaces", list)
	f.req.Generation = f.d.Count("computer.generation")
	f.req.OperationID, f.calls = "again", nil
	f.ask()
	if a := f.wait(t); a.State != "done" || !slices.Contains(f.calls, "verify") || slices.Contains(f.calls, "git") {
		t.Fatal(a, f.calls)
	}
}

func TestOnlyAContinuationReturnsAnEarlierConnection(t *testing.T) {
	for _, kind := range []string{"addition", "removal"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			f.withResume()
			f.req.Access, f.req.Commands, f.req.FilePolicy = "", "", ""
			f.fail, f.status = "verify", "refused"
			f.ask()
			if a := f.wait(t); a.State != "failed" || !a.LeftStopped {
				t.Fatal(a)
			}
			f.fail = ""
			for _, id := range []string{"second", "third"} {
				f.req.OperationID = id
				before := len(f.calls)
				f.ask()
				if a := f.wait(t); a.State != "done" || !a.LeftStopped || a.Reconnected || !slices.Contains(f.calls[before:], "verify") || slices.Contains(f.calls, "start") {
					t.Fatal(a, f.calls)
				}
			}
			// One that found no connection takes over none that the check ended.
			f.added = true
			f.req.OperationID, f.req.Continues = "offline", kind
			f.ask()
			if a := f.wait(t); a.State != "done" || !a.LeftStopped || a.Reconnected || slices.Contains(f.calls, "start") {
				t.Fatal(a, f.calls)
			}
			// The acknowledged command ended a live connector before its follow-up.
			f.returning.Ended(true)
			f.added = true
			f.req.OperationID, f.req.Continues, f.req.PreviousRuntime = "follow", kind, "old"
			f.ask()
			if a := f.wait(t); a.State != "done" || a.LeftStopped || !a.Reconnected || f.deps.Resume.OwesGuide() {
				t.Fatal(a, f.calls)
			}
		})
	}
}

func TestDisconnectBeforeLostStopCannotReleaseIt(t *testing.T) {
	f := setup(t)
	f.fail, f.status = "stop", "unknown"
	f.before = func(step access.Step) {
		if step.Kind == "stop" {
			f.stops++
			f.confirmed = f.stops
		}
	}
	f.ask()
	if a := f.wait(t); a.State != "unknown" || a.Step != "stop" {
		t.Fatal(a)
	}
	f.req.OperationID = "earlier"
	if f.ask() != "unknown" || f.wait(t).Step != "stop" || len(f.calls) != 1 {
		t.Fatal(f.calls)
	}
	f.stops++
	f.confirmed = f.stops
	f.req.OperationID = "later"
	if f.ask() != "running" || f.wait(t).State != "done" {
		t.Fatal(f.calls)
	}
}

func TestLostAnswerAfterEachEffect(t *testing.T) {
	for _, kind := range []string{"stop", "access", "policy", "commands", "verify", "git", "check", "start"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			if kind == "start" {
				f.withResume()
			}
			f.fail, f.status = kind, "unknown"
			f.ask()
			a := f.wait(t)
			if a.State != "unknown" || a.Step != kind || a.Code != "lost" || slices.Index(f.calls, kind) != len(f.calls)-1 {
				t.Fatal(a, f.calls)
			}
			f.req.PreviousCommands = f.d.Text("computer.commands")
			if kind == "start" {
				if f.deps.Resume.OwesGuide() {
					t.Fatal("lost start did not spend the return")
				}
				live := f.d
				f.d = f.d.With(runtimePath, nil)
				f.req.Generation = f.d.Count("computer.generation")
				for _, continuation := range []string{"", "removal"} {
					f.req.OperationID = "offline-" + continuation
					f.req.Continues = continuation
					f.ask()
					if got := f.wait(t); got.State != "done" || got.Reconnected || slices.Contains(f.calls[slices.Index(f.calls, "start")+1:], "start") {
						t.Fatal(got, f.calls)
					}
				}
				f.req.Continues = ""
				f.d = live
			}
			f.req.OperationID = "next"
			f.req.Generation = f.d.Count("computer.generation")
			if kind != "stop" {
				f.fail = ""
				if f.ask() != "running" {
					t.Fatal("new approval held after settlement")
				}
				next := f.wait(t)
				if kind == "start" {
					// The fake always returns the same generation.
					between := f.calls[slices.Index(f.calls, "start")+1:]
					if next.State != "failed" || next.Step != "start" || fmt.Sprint(between) != "[verify verify stop verify start]" {
						t.Fatal(next, between)
					}
				} else if next.State != "done" {
					t.Fatal(next, f.calls)
				}
				if f.results["first"].answer != a {
					t.Fatal("old result changed")
				}
				return
			}
			if f.ask() != "unknown" {
				t.Fatal("matching saved state settled a lost stop")
			}
			if len(f.calls) != slices.Index(f.calls, kind)+1 {
				t.Fatal(f.calls)
			}
		})
	}
}

func TestOwnerStopBeforeEachStep(t *testing.T) {
	for n := range 12 {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := setup(t)
			reads := 0
			f.read = func() {
				reads++
				if reads == 2+n*2 {
					f.stops++
				}
			}
			f.ask()
			a := f.wait(t)
			if f.stops != 1 || a.State != "done" || a.LeftStopped || a.Reconnected || slices.Contains(f.calls, "start") {
				t.Fatal(n, a, f.calls)
			}
		})
	}
}

func TestWithdrawalOverUncertaintyOrFailedStop(t *testing.T) {
	for _, kind := range []string{"access", "commands"} {
		for _, status := range []string{"refused", "unknown", "prior"} {
			f := setup(t)
			f.req.Access, f.req.Commands = "", ""
			if kind == "access" {
				f.req.Access = "read"
			} else {
				f.req.Commands = "none"
			}
			f.fail, f.status = "stop", status
			want := "[stop " + kind + "]"
			if status == "prior" {
				f.d = f.d.With("setup.connect.outcomeUnknown", true)
				want = "[" + kind + "]"
			}
			f.ask()
			a := f.wait(t)
			if fmt.Sprint(f.calls) != want || a.State == "done" {
				t.Fatal(a, f.calls)
			}
		}
	}
}

func TestForeignWriteAndChangedExclusion(t *testing.T) {
	for _, during := range []bool{false, true} {
		f := setup(t)
		reads := 0
		f.read = func() {
			reads++
			if !during && reads == 4 {
				f.d = f.d.With("computer.generation", 3.0)
			}
			if during && reads == 11 {
				list := f.d.List("computer.workspaces")
				list[0] = list[0].(*document.Object).With("excludedPaths", []any{"/one/private"})
				f.d = f.d.With("computer.workspaces", list)
			}
		}
		f.ask()
		a := f.wait(t)
		if a.State == "done" || slices.Contains(f.calls, "git") || slices.Contains(f.calls, "start") || !during && len(f.calls) != 1 {
			t.Fatal(a, f.calls)
		}
	}
}

func TestPartialChangesStaySaved(t *testing.T) {
	for _, kind := range []string{"access", "git", "second", "start"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			f.status = "refused"
			f.before = func(s access.Step) {
				if kind == "second" && s.WorkspaceID == "two" {
					f.fail = "verify"
				}
			}
			switch kind {
			case "access", "git":
				list := f.d.List("computer.workspaces")
				for i, item := range list {
					list[i] = item.(*document.Object).With("access", "write").With("gitHistoryApproved", true)
				}
				f.d = f.d.With("computer.workspaces", list).With("computer.commands", "workspace").With("computer.filePolicy", "approved-roots-v1")
				f.req.PreviousCommands = "workspace"
				f.req.GitHistoryApproved = new(false)
				if kind == "access" {
					f.req.Access = "read"
				}
				f.fail = "verify"
			case "start":
				f.fail = "start"
			}
			f.ask()
			a := f.wait(t)
			if a.Saved || !a.LeftStopped || a.Reconnected || a.Code != "denied" {
				t.Fatal(a, f.calls)
			}
			if kind == "start" {
				if a.State != "done" || a.Step != "start" || f.calls[len(f.calls)-2] != "check" {
					t.Fatal(a, f.calls)
				}
				return
			}
			if a.State != "failed" || a.Step != "verify" || slices.Contains(f.calls, "start") {
				t.Fatal(a, f.calls)
			}
			if kind == "second" {
				if a.WorkspaceID != "two" {
					t.Fatal(a)
				}
				return
			}
			list := f.d.List("computer.workspaces")
			first := list[0].(*document.Object)
			if first.Flag("gitHistoryApproved") || !list[1].(*document.Object).Flag("gitHistoryApproved") || first.Text("access") != f.req.Access || fmt.Sprint(f.calls) != "[stop "+kind+" verify]" {
				t.Fatal(a, f.calls)
			}
		})
	}
}

func TestWithdrawalOnEveryEarlyEnd(t *testing.T) {
	for _, tc := range []struct {
		name  string
		read  int
		want  string
		calls string
	}{
		{"stale consent", 0, "changed", "[commands]"},
		{"refused stop", 0, "failed", "[stop commands]"},
		{"before stop", 2, "unknown", "[commands]"},
		{"confirmed stop", 3, "unknown", "[stop commands]"},
		{"after stop", 4, "unknown", "[stop commands]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			f.req.Access, f.req.Commands = "", "none"
			if tc.want == "changed" {
				f.req.Generation++
			}
			reads := 0
			f.read = func() {
				reads++
				if reads == tc.read {
					f.d = f.d.With("setup.connect.outcomeUnknown", true)
				}
			}
			if tc.want == "failed" {
				f.fail, f.status = "stop", "refused"
			}
			f.ask()
			if a := f.wait(t); a.State != tc.want || fmt.Sprint(f.calls) != tc.calls {
				t.Fatal(a, f.calls)
			}
		})
	}
	// Stale consent remains the first failure even if the withdrawal loses its answer.
	f := setup(t)
	f.req.Access, f.req.Commands = "", "none"
	f.req.Generation++
	f.fail, f.status = "commands", "unknown"
	f.ask()
	if a := f.wait(t); a.State != "changed" || a.Code != reason("changed") || fmt.Sprint(f.calls) != "[commands]" {
		t.Fatal(a, f.calls)
	}
	f = setup(t)
	f.d = f.d.With("computer.commands", "workspace")
	f.req.Access, f.req.Commands, f.req.FilePolicy = "", "none", ""
	f.fail, f.status = "commands", "unknown"
	f.ask()
	if a := f.wait(t); a.State != "unknown" || a.Step != "commands" || fmt.Sprint(f.calls) != "[stop commands]" {
		t.Fatal(a, f.calls)
	}
}

func TestRunsInSavedOrder(t *testing.T) {
	f := setup(t)
	if f.ask() != "running" {
		t.Fatal("not running")
	}
	a := f.wait(t)
	if a.State != "done" || !a.Reconnected || a.LeftStopped || fmt.Sprint(f.calls) != "[stop access policy commands verify git verify verify git verify check start]" {
		t.Fatalf("%+v %v", a, f.calls)
	}
}

func TestStartAfterFolderChange(t *testing.T) {
	for _, tc := range []struct {
		name      string
		live      bool
		owed      bool
		refused   bool
		connected bool
		want      string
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
		status string
		want   string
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
	for id, snapshot := range map[string]*document.Object{
		"cached":  ready,
		"changed": changed,
	} {
		f.d = snapshot
		f.req.OperationID = id
		if f.ask() != "unknown" || fmt.Sprint(f.calls) != "[stop]" {
			t.Fatal(id, f.calls)
		}
	}
}

func TestWithdrawalsPrecedeGrantsAndSurviveLostAnswers(t *testing.T) {
	for _, tc := range []struct {
		lost string
		want string
	}{
		{"stop", "[stop access commands git]"},
		{"access", "[stop access commands git]"},
		{"commands", "[stop access commands]"},
		{"policy", "[stop access commands policy]"},
	} {
		t.Run(tc.lost, func(t *testing.T) {
			f := setup(t)
			list := f.d.List("computer.workspaces")
			list[0] = list[0].(*document.Object).With("access", "write").With("gitHistoryApproved", true)
			f.d = f.d.With("computer.workspaces", list).With("computer.commands", "full")
			f.req.PreviousCommands = "full"
			f.req.Access, f.req.GitHistoryApproved = "read", new(false)
			f.fail, f.status = tc.lost, "unknown"
			f.before = func(step access.Step) {
				if step.Kind == "commands" && step.Generation != nil {
					t.Error("generation-bound withdrawal")
				}
			}
			f.ask()
			a := f.wait(t)
			if a.State != "unknown" || a.Step != tc.lost || a.Code != "lost" || fmt.Sprint(f.calls) != tc.want {
				t.Fatal(a, f.calls)
			}
			w := f.d.List("computer.workspaces")[0].(*document.Object)
			if w.Text("access") != "read" || w.Flag("gitHistoryApproved") || f.d.Text("computer.commands") != "workspace" {
				t.Fatal("lost withdrawal")
			}
		})
	}
}

func TestStaleWorkspaceGrantLeavesNewFullDecision(t *testing.T) {
	f := setup(t)
	f.req.Access = ""
	f.d = f.d.With("computer.commands", "full").With("computer.generation", 2.0)
	f.ask()
	if a := f.wait(t); a.State != "changed" || len(f.calls) != 0 || f.d.Text("computer.commands") != "full" {
		t.Fatal(a, f.calls, f.d.Text("computer.commands"))
	}
}

func full(t *testing.T) *fixture {
	f := setup(t)
	f.req.Access, f.req.FilePolicy, f.req.Commands = "", "", "full"
	return f
}

func TestFullRestoresChecksAndConnection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*fixture)
		calls string
	}{
		{"connected", func(*fixture) {}, "[stop commands verify check start]"},
		{"disconnected", func(f *fixture) { f.d = f.d.With(runtimePath, nil) }, "[commands verify check]"},
		{"several folders", func(f *fixture) {
			list := f.d.List("computer.workspaces")
			f.d = f.d.With("computer.workspaces", append(list, list[1].(*document.Object).With("workspaceId", "three").With("root", "/three")))
			f.req.FolderIDs = append(f.req.FolderIDs, "three")
		}, "[stop commands verify check check start]"},
		{"already saved", func(f *fixture) {
			f.d = f.d.With("computer.commands", "full")
			f.req.PreviousCommands = "full"
		}, "[stop commands verify check start]"},
		{"unbound target", func(f *fixture) {
			list := f.d.List("computer.workspaces")
			list[0] = list[0].(*document.Object).Without("rootIdentity")
			f.d = f.d.With("computer.workspaces", list)
		}, "[stop commands verify start]"},
		{"no identified folder", func(f *fixture) {
			list := f.d.List("computer.workspaces")
			for i, item := range list {
				list[i] = item.(*document.Object).Without("rootIdentity")
			}
			f.d = f.d.With("computer.workspaces", list)
		}, "[stop commands start]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := full(t)
			tc.edit(f)
			before := f.d.List("computer.workspaces")
			f.ask()
			a := f.wait(t)
			connected := slices.Contains(f.calls, "start")
			if a.State != "done" || a.Step != "" || a.Code != "" || a.Reconnected != connected || a.LeftStopped ||
				fmt.Sprint(f.calls) != tc.calls || slices.Contains(f.calls, "git") {
				t.Fatal(a, f.calls)
			}
			for i, item := range f.d.List("computer.workspaces") {
				w := item.(*document.Object)
				if !document.Same(before[i].(*document.Object).Get("rootIdentity"), w.Get("rootIdentity")) ||
					w.Flag("gitHistoryApproved") || (w.At("accessCheck") != nil) != (w.At("rootIdentity") != nil) {
					t.Fatal("bound or approved", w.Text("workspaceId"))
				}
			}
		})
	}
}

func TestFullIsSavedWhileCheckingTheFolders(t *testing.T) {
	f := full(t)
	f.before = func(step access.Step) {
		if step.Kind == "check" {
			a, err := f.ObserveGuide(context.Background(), ObserveGuideCommand{OperationID: f.req.OperationID})
			if err != nil || !a.Saved || a.State != "running" {
				t.Error(a, err)
			}
		}
	}
	f.ask()
	if a := f.wait(t); !a.Saved || a.State != "done" || !slices.Contains(f.calls, "check") {
		t.Fatal(a, f.calls)
	}
}

func TestFullStaysSavedWhenRestoringFails(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		status string
		state  string
		id     string
		calls  string
	}{
		{"verify", "refused", "failed", "one", "[stop commands verify]"},
		{"check", "refused", "failed", "two", "[stop commands verify check]"},
		{"verify", "unknown", "unknown", "one", "[stop commands verify]"},
		{"check", "unknown", "unknown", "two", "[stop commands verify check]"},
		{"start", "failed", "failed", "", "[stop commands verify check start]"},
		{"start", "refused", "done", "", "[stop commands verify check start]"},
		{"start", "unknown", "unknown", "", "[stop commands verify check start]"},
	} {
		t.Run(tc.kind+"/"+tc.status, func(t *testing.T) {
			f := full(t)
			f.withResume()
			f.fail, f.status = tc.kind, tc.status
			f.ask()
			a := f.wait(t)
			// A start that lost its answer left a runtime, which retires the notice.
			if !a.Saved || a.State != tc.state || a.Step != tc.kind || a.WorkspaceID != tc.id || a.Code == "" || a.Reconnected ||
				a.LeftStopped == access.Live(f.d) ||
				f.d.Text("computer.commands") != "full" || fmt.Sprint(f.calls) != tc.calls {
				t.Fatal(a, f.calls)
			}
		})
	}
}

func TestSavedFullWithACaveatRestoresNothing(t *testing.T) {
	f := full(t)
	f.fail, f.status = "commands", "done"
	f.ask()
	if a := f.wait(t); !a.Saved || a.State != "done" || a.Code != "denied" || fmt.Sprint(f.calls) != "[stop commands]" {
		t.Fatal(a, f.calls)
	}
}

func TestOwnerStopDuringAFullRestoreWins(t *testing.T) {
	for _, kind := range []string{"commands", "verify", "check"} {
		t.Run(kind, func(t *testing.T) {
			f := full(t)
			f.before = func(s access.Step) {
				if s.Kind == kind {
					f.stops++
				}
			}
			f.ask()
			a := f.wait(t)
			if a.State != "done" || a.Reconnected || a.LeftStopped || slices.Contains(f.calls, "start") || f.d.Text("computer.commands") != "full" {
				t.Fatal(a, f.calls)
			}
		})
	}
}

// A Full that found the connection already taken away by an earlier change
// gives it back once, unless the owner disconnected meanwhile.
func TestFullGivesBackAnOwedConnection(t *testing.T) {
	for _, disconnected := range []bool{false, true} {
		t.Run(fmt.Sprintf("disconnected=%t", disconnected), func(t *testing.T) {
			f := setup(t)
			f.withResume()
			f.req.Access, f.req.Commands, f.req.FilePolicy = "", "", ""
			f.fail, f.status = "verify", "refused"
			f.ask()
			if a := f.wait(t); a.State != "failed" || !a.LeftStopped || access.Live(f.d) {
				t.Fatal(a, f.calls)
			}
			if disconnected {
				f.stops++
				if err := f.returning.Stop(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			f.fail = ""
			for i, id := range []string{"full", "again"} {
				f.req.OperationID, f.req.Commands = id, "full"
				f.req.Generation = f.d.Count("computer.generation")
				f.req.PreviousCommands = f.d.Text("computer.commands")
				f.req.CommandGeneration = new(f.d.Count("computer.commandGeneration"))
				if i == 1 {
					f.d = f.d.With(runtimePath, nil)
				}
				before := len(f.calls)
				f.ask()
				a := f.wait(t)
				started := i == 0 && !disconnected
				if a.State != "done" || a.Reconnected != started || slices.Contains(f.calls[before:], "start") != started {
					t.Fatal(a, f.calls)
				}
			}
		})
	}
}

// The stop of this change gains the permission where the runtime was not ready.
func TestFullGivesBackTheUnreadyConnectionItStopped(t *testing.T) {
	f := full(t)
	f.withResume()
	f.d = f.d.With(runtimePath+".state", "unreachable")
	f.ask()
	if a := f.wait(t); a.State != "done" || !a.Reconnected || a.LeftStopped || fmt.Sprint(f.calls) != "[stop commands verify check start]" {
		t.Fatal(a, f.calls)
	}
}

func TestChangedScopeEndsAFullRestore(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*document.Object) *document.Object
	}{
		{"uncertain", func(d *document.Object) *document.Object { return d.With("setup.connect.outcomeUnknown", true) }},
		{"disconnect", func(d *document.Object) *document.Object { return d.With("connectors.secureMcp.credential", "missing") }},
		{"identity", func(d *document.Object) *document.Object {
			list := d.List("computer.workspaces")
			list[1] = list[1].(*document.Object).With("rootIdentity.inode", "999")
			return d.With("computer.workspaces", list)
		}},
		{"commands", func(d *document.Object) *document.Object { return d.With("computer.commands", "none") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := full(t)
			moved := false
			f.read = func() {
				// The first read after the verification was accepted.
				if !moved && len(f.calls) == 3 && f.d.At("setup.computer.verified") != nil {
					f.read = func() {
						if !moved {
							moved, f.d = true, tc.edit(f.d)
						}
					}
				}
			}
			f.ask()
			a := f.wait(t)
			want := "changed"
			if tc.name == "uncertain" {
				want = "unknown"
			}
			// The step left to restore says that Full itself is saved.
			if a.State != want || a.Step != "check" || a.Reconnected || fmt.Sprint(f.calls) != "[stop commands verify]" {
				t.Fatal(a, f.calls)
			}
		})
	}
}

func TestClosingAfterTheFullWriteKeepsItsOutcome(t *testing.T) {
	f := full(t)
	f.before = func(s access.Step) {
		if s.Kind == "commands" {
			_ = f.CloseGuide(context.Background(), CloseGuideCommand{SealOnly: true})
		}
	}
	f.ask()
	if a := f.wait(t); a.State != "done" || a.Step != "" || a.Code != "" || fmt.Sprint(f.calls) != "[stop commands]" {
		t.Fatal(a, f.calls)
	}
}

// Off and Workspace only already restored what their own write withdrew.
func TestEveryCommandSwitchRestores(t *testing.T) {
	for _, tc := range []struct {
		from  string
		to    string
		calls string
	}{
		{"full", "workspace", "[stop commands verify git verify verify git verify check start]"},
		{"none", "workspace", "[stop commands verify git verify verify git verify check start]"},
		{"full", "none", "[stop commands verify check start]"},
		{"none", "full", "[stop commands verify check start]"},
		{"workspace", "full", "[stop commands verify check start]"},
	} {
		t.Run(tc.from+"-"+tc.to, func(t *testing.T) {
			f := full(t)
			f.d = f.d.With("computer.commands", tc.from).With("computer.filePolicy", "approved-roots-v1")
			f.req.Commands, f.req.PreviousCommands = tc.to, tc.from
			f.ask()
			if a := f.wait(t); a.State != "done" || !a.Reconnected || fmt.Sprint(f.calls) != tc.calls {
				t.Fatal(a, f.calls)
			}
		})
	}
}

// checked answers the guide's check with what the folder's owner said.
type checked struct {
	capabilityport.GuideFolder
	outcome connector.Outcome
}

func (c checked) Check(context.Context, capabilityport.FolderCheckParams) (*capabilityport.FolderCheckResult, error) {
	return &capabilityport.FolderCheckResult{Outcome: c.outcome}, nil
}

func TestACheckIsJudgedAsTheGuideShowsIt(t *testing.T) {
	for _, one := range []struct {
		outcome connector.Outcome
		status  string
		code    string
	}{
		{connector.Succeeded(), "done", ""},
		{connector.Outcome{
			Status: connector.RecordDone,
			Code:   "WORKSPACE_PATH_REFUSED",
		}, "failed", "WORKSPACE_PATH_REFUSED"},
		{connector.Declined("WORKSPACE_ROOT_CHANGED"), "refused", "WORKSPACE_ROOT_CHANGED"},
		{connector.Uncertain("SETTINGS_WRITE_FAILED"), "unknown", "SETTINGS_WRITE_FAILED"},
	} {
		s := New(Deps{Folder: checked{outcome: one.outcome}})
		if got := s.check(context.Background(), access.Step{Kind: "check"}); got.Status != one.status || got.Code != one.code {
			t.Error(one.outcome, got)
		}
	}
}

// Synthetic document owner. No native folder or connector is touched.
type fixture struct {
	*Service
	d         *document.Object
	req       access.Request
	calls     []string
	stops     uint64
	confirmed uint64
	owed      bool
	added     bool
	returning *permission
	before    func(access.Step)
	read      func()
	fail      string
	status    string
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
	f := &fixture{
		d: v.(*document.Object),
		req: access.Request{
			OperationID:         "first",
			WorkspaceID:         "one",
			Generation:          1,
			ConnectorGeneration: 1,
			Credential:          "stored",
			TunnelID:            "t",
			ExecutableSHA256:    "sha",
			BuildID:             "build",
			FolderIDs:           []string{"two", "one"},
			Access:              "write",
			FilePolicy:          "approved-roots-v1",
			Commands:            "workspace",
			PreviousCommands:    "none",
			CommandGeneration:   new(uint64(0)),
		},
	}
	f.Service = New(Deps{
		Settings:   f,
		Authority:  f,
		Connection: f,
		Resume:     f,
		Folder:     f,
		BuildID:    "build",
		IDs:        freshIDs(func() string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", len(f.calls)+1) }),
	})
	return f
}

func (f *fixture) NewlyAdded(params capabilityport.NewlyAddedParams) bool {
	if !f.added || params.WorkspaceID != "one" || params.Generation != 1 {
		return false
	}
	f.added = false
	return true
}

// permission answers for the owner of the resume: one start for each live
// connector that a change ended, and none once the owner stopped it.
type permission struct {
	owed    bool
	stopped bool
}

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

func (f *fixture) StopGuide(ctx context.Context) capabilityport.GuideResult {
	answer := f.ApplyGuide(ctx, access.Step{Kind: "stop"})
	answer.StopNumber = f.stops
	if f.returning != nil && answer.Status == "done" {
		f.returning.Ended(true)
	}
	return answer
}

func (f *fixture) StartGuide(ctx context.Context, n uint64) capabilityport.GuideResult {
	if n != f.stops || f.returning != nil && f.returning.GivesBack() != "" {
		return capabilityport.GuideResult{Status: "refused"}
	}
	return f.ApplyGuide(ctx, access.Step{Kind: "start"})
}

func (f *fixture) Check(ctx context.Context, c capabilityport.FolderCheckParams) (*capabilityport.FolderCheckResult, error) {
	got := f.ApplyGuide(ctx, access.Step{
		Kind:        "check",
		WorkspaceID: c.WorkspaceID,
		CheckID:     c.CheckID,
		Generation:  c.Generation,
	})
	status := map[string]connector.RecordStatus{
		"done":    connector.RecordDone,
		"failed":  connector.RecordDone,
		"refused": connector.RecordRefused,
	}[got.Status]
	if status == 0 {
		status = connector.RecordUnknown
	}
	return &capabilityport.FolderCheckResult{Outcome: connector.Outcome{
		Status: status,
		Code:   got.Code,
	}}, nil
}

func (f *fixture) ApplyGuide(_ context.Context, s access.Step) capabilityport.GuideResult {
	if f.before != nil {
		f.before(s)
	}
	f.calls = append(f.calls, s.Kind)
	if f.fail == s.Kind && f.status != "unknown" {
		return capabilityport.GuideResult{
			Status: f.status,
			Code:   "denied",
		}
	}
	if s.Revision != nil && *s.Revision != f.d.Count("revision") {
		return capabilityport.GuideResult{
			Status: "refused",
			Code:   "WORKSPACE_ROOT_CHANGED",
		}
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
		return capabilityport.GuideResult{
			Status: "unknown",
			Code:   "lost",
		}
	}
	return capabilityport.GuideResult{Status: "done"}
}

func (f *fixture) ask() string {
	a, _ := f.GuideFolder(context.Background(), GuideFolderCommand{Request: f.req})
	return a.State
}

func (f *fixture) wait(t *testing.T) access.Answer {
	t.Helper()
	f.mu.Lock()
	r := f.results[f.req.OperationID]
	f.mu.Unlock()
	if r == nil {
		t.Fatal("not admitted")
	}
	select {
	case <-r.done:
	case <-time.After(3 * time.Second):
		t.Fatal("run blocked")
	}
	a, _ := f.ObserveGuide(context.Background(), ObserveGuideCommand{OperationID: f.req.OperationID})
	return a.Answer
}

func (f *fixture) withResume() {
	f.returning = &permission{}
	f.deps.Resume = f.returning
}

type freshIDs func() string

func (f freshIDs) NewID() string {
	return f()
}
