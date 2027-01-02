package process

import (
	"context"
	"errors"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestRetainedReadPhysicalQualificationRequiresReadAndRechecksOwners(t *testing.T) {
	for _, mode := range []string{"denied-before", "withdraw-during-probe", "expire-during-probe", "policy-during-probe", "physical-policy-during-probe"} {
		t.Run(mode, func(t *testing.T) {
			s, c, original, r, p := setup(t)
			start(t, s)
			c.now = original.deadline
			read := readAuthority(c, original)
			workspace := workspaceFixture(s, read)
			o, err := s.newConnectorObserver(connected(s, read), workspace)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "denied-before":
				read.p.Grant.Capabilities = nil
			case "withdraw-during-probe":
				workspace.before = func() { read.revoked = true }
			case "expire-during-probe":
				workspace.before = func() { c.now = read.deadline }
			case "policy-during-probe":
				workspace.before = func() { read.a.Capabilities = nil }
			case "physical-policy-during-probe":
				workspace.before = func() { read.a.Workspaces[0].Root = "/workspace" }
			}
			out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"})
			wantProbes := 1
			if mode == "denied-before" {
				wantProbes = 0
			}
			if out != nil || err == nil || workspace.calls != wantProbes || p.child.reads != 0 || p.calls != 1 || r.calls != 1 || p.child.cancels != 0 {
				t.Fatal("physical probe bypassed current READ gates", out, err)
			}
		})
	}
}

func TestRetainedReadRequiresFreshPhysicalRootEvenWhenApprovalIsUnchanged(t *testing.T) {
	changes := map[string]func(*observedWorkspace){
		"workspace":   func(w *observedWorkspace) { w.value.WorkspaceID = "other" },
		"root":        func(w *observedWorkspace) { w.value.Root = "/other" },
		"device":      func(w *observedWorkspace) { w.value.RootIdentity.Device = "3" },
		"inode":       func(w *observedWorkspace) { w.value.RootIdentity.Inode = "3" },
		"missing":     func(w *observedWorkspace) { w.value = nil },
		"unavailable": func(w *observedWorkspace) { w.err = errors.New("private physical probe detail") },
	}
	for name, change := range changes {
		for _, phase := range []string{"before", "during"} {
			t.Run(name+"/"+phase, func(t *testing.T) {
				s, c, original, r, p := setup(t)
				start(t, s)
				c.now = original.deadline
				read := readAuthority(c, original)
				workspace := workspaceFixture(s, read)
				o, err := s.newConnectorObserver(connected(s, read), workspace)
				if err != nil {
					t.Fatal(err)
				}
				approval := read.a.Clone()
				if phase == "before" {
					change(workspace)
				} else {
					p.child.afterRead = func() { change(workspace) }
				}
				out, err := o.Read(context.Background(), outputCommand{Handle: "owned-child"})
				wantReads, wantProbes := 0, 1
				if phase == "during" {
					wantReads, wantProbes = 1, 2
				}
				if out != nil || err == nil || err.Error() == "private physical probe detail" || p.child.reads != wantReads || workspace.calls != wantProbes ||
					!authority.SameApprovalPolicy(approval, read.a) || p.calls != 1 || r.calls != 1 || p.child.cancels != 0 {
					t.Fatal("saved approval substituted for current physical proof", out, err)
				}
			})
		}
	}
}

func TestRetainedReadAuthorityPortFailuresNeverDisclose(t *testing.T) {
	for _, mode := range []string{"zero", "twice", "raw-error", "swallowed-denial", "expired-during-read", "cancelled-during-read"} {
		t.Run(mode, func(t *testing.T) {
			s, c, original, r, p := setup(t)
			start(t, s)
			c.now = original.deadline
			read := readAuthority(c, original)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var current observationAuthority = read
			switch mode {
			case "zero":
				read.count = -1
			case "twice":
				read.count = 2
			case "raw-error":
				read.rawError = errors.New("private host detail")
			case "swallowed-denial":
				read.revoked = true
				current = swallowedObservation{read}
			case "expired-during-read":
				p.child.afterRead = func() { c.now = read.deadline }
			case "cancelled-during-read":
				p.child.afterRead = cancel
			}
			o, err := s.newConnectorObserver(connected(s, current), workspaceFixture(s, read))
			if err != nil {
				t.Fatal(err)
			}
			out, err := o.Read(ctx, outputCommand{Handle: "owned-child"})
			if out != nil || err == nil || err.Error() == "private host detail" || p.calls != 1 || r.calls != 1 || p.child.cancels != 0 {
				t.Fatal("authority port failure accepted", out, err)
			}
			if mode != "expired-during-read" && mode != "cancelled-during-read" && p.child.reads != 0 {
				t.Fatal("read after preflight failure")
			}
		})
	}
}

type swallowedObservation struct {
	*startedExecution
}

func (e swallowedObservation) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

	e.startedExecution.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: id,
		Inspect:       inspect,
	})
	return nil
}
