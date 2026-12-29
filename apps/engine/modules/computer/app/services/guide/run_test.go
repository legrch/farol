package guide

import (
	"fmt"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

func TestLostAnswerAfterEachEffect(t *testing.T) {
	for _, kind := range []string{"stop", "access", "policy", "commands", "verify", "git", "check", "start"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			if kind == "start" {
				f.withResume(t)
			}
			f.fail, f.status = kind, "unknown"
			f.ask()
			a := f.wait(t)
			if a.State != "unknown" || a.Step != kind || a.Code != "lost" || slices.Index(f.calls, kind) != len(f.calls)-1 {
				t.Fatal(a, f.calls)
			}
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
			if !a.LeftStopped || a.Reconnected || a.Code != "denied" {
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
		name        string
		read        int
		want, calls string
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
	// What became of the withdrawal is told, whatever ended the run before it.
	f := setup(t)
	f.req.Access, f.req.Commands = "", "none"
	f.req.Generation++
	f.fail, f.status = "commands", "unknown"
	f.ask()
	if a := f.wait(t); a.State != "unknown" || a.Step != "commands" || fmt.Sprint(f.calls) != "[commands]" {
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
