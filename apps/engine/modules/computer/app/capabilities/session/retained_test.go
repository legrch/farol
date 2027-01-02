package session

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

func TestRunningChecksTheOriginalCeilingAndFixedDeadline(t *testing.T) {
	h := newHarness(t)
	approval := h.ports.approval.Clone()
	approval.Commands = authority.FullCommands
	participant := authority.Participant{ParticipantID: "participant"}
	participant.Grant.Commands = authority.FullCommands
	host := connector.Host{
		Client:              identity.ChatGPT,
		ProfileID:           "profile",
		ConnectorGeneration: 7,
	}
	slot := &Slot[parts]{host: host}
	ceiling := connector.ExecutionCeiling{
		Participant: participant,
		Approval:    approval,
	}
	b, err := h.service.join(slot, ceiling, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.journal = backgroundStore{authority.Snapshot{
		Participant: &participant,
		Approval:    &approval,
	}}
	r := running{
		owner:    b,
		binding:  authority.Binding{ParticipantID: "participant"},
		deadline: h.clock.Now().Add(time.Minute),
	}
	check := func(want bool) {
		t.Helper()
		calls := 0
		err := r.WithSnapshot(t.Context(), repoport.WithSnapshotParams{
			ParticipantID: "participant",
			Inspect: func(v authority.Snapshot) error {
				calls++
				if !v.Participant.Grant.ExpiresAt.Equal(r.Deadline()) {
					t.Fatal("renewed command")
				}
				return nil
			},
		})
		if (err == nil) != want || (calls == 1) != want {
			t.Fatal(want, calls, err)
		}
	}
	check(true)
	approval.Commands = authority.NoCommands
	check(false)
	approval.Commands = authority.FullCommands
	participant.Grant.AuthorityID = "different"
	check(false)
	participant.Grant.AuthorityID = ""
	approval.ExpiresAt = approval.ExpiresAt.Add(time.Hour)
	check(true)
	h.clock.now = r.deadline
	check(false)
	slot.host.ConnectorGeneration++
	if _, err := h.service.join(slot, ceiling, b); err == nil {
		t.Fatal("joined different configuration")
	}
}

// The retained participant decision: a participant that is no longer live is
// forgotten; a failed liveness read refuses and keeps it; a live one of
// another generation is revoked once, and an unacknowledged revocation
// refuses this Open and every later one that reads the participant live,
// without another revocation; an exact live match is resumed under its
// identity.
func TestOpenRetainedParticipantDecision(t *testing.T) {
	retain := func(t *testing.T) (*harness, authority.Participant) {
		h := newHarness(t)
		if _, err := h.openWith(h.openCommand("first")); err != nil {
			t.Fatal(err)
		}
		launch := h.ports.launch
		grant, err := authority.Derive(launch.Approval, launch.Admission, h.clock.now)
		if err != nil {
			t.Fatal(err)
		}
		seal, err := authority.Create(*grant, launch.Participant)
		if err != nil {
			t.Fatal(err)
		}
		h.service.current.participant.Seal = seal.Clone()
		if _, err = h.close("close", nil); err != nil || h.service.retained == nil {
			t.Fatal("not retained", err)
		}
		h.calls.take()
		h.ports.ids = 10
		return h, *seal
	}
	t.Run("not live", func(t *testing.T) {
		h, _ := retain(t)
		if _, err := h.openWith(h.openCommand("next")); err != nil || h.service.retained != nil {
			t.Fatal(err)
		}
		if log := h.calls.take(); !slices.Contains(log, "snapshot id-4*") || !slices.Contains(log, "publish*") || slices.Contains(log, "withdraw retained id-4") {
			t.Fatal(log)
		}
	})
	t.Run("snapshot failure", func(t *testing.T) {
		h, _ := retain(t)
		h.ports.snapshotErr = errors.New("store")
		if _, err := h.openWith(h.openCommand("next")); !errors.Is(err, h.ports.snapshotErr) || unknownPublication(err) || h.service.retained == nil {
			t.Fatal(err)
		}
		log := h.calls.take()
		if !slices.Equal(log[len(log)-3:], []string{"snapshot id-4*", "guard close", "gate free"}) {
			t.Fatal(log)
		}
		// A plain refusal after the claim: it consumed its attempt and
		// installed no slot (boot TestComputerConnectorRetainedParticipantDecisionCallsTheJournalExactly).
		if len(h.service.recentOpens) != 2 || h.service.current != nil {
			t.Fatal("attempts or slot", len(h.service.recentOpens), h.service.current)
		}
	})
	t.Run("another client at the same generation", func(t *testing.T) {
		h, seal := retain(t)
		h.ports.live = &seal
		h.service.retained.Client = identity.ClaudeLocal
		out, err := h.openWith(h.openCommand("next"))
		if err != nil || out.Opened.Execution.ParticipantID == seal.ParticipantID || h.ports.launch.Host.Client != identity.ChatGPT {
			t.Fatal("resumed a foreign participant", out, err)
		}
	})
	t.Run("other generation", func(t *testing.T) {
		h, seal := retain(t)
		h.ports.live = &seal
		cmd := h.openCommand("next")
		cmd.ConnectorGeneration = "8"
		out, err := h.openWith(cmd)
		if err != nil || out.Opened.Execution.ParticipantID != "id-14" || h.service.retained != nil {
			t.Fatal(out, err)
		}
		if log := h.calls.take(); countOf(log, "withdraw retained id-4") != 1 || slices.Index(log, "withdraw retained id-4") > slices.Index(log, "owner id-14*") {
			t.Fatal(log)
		}
	})
	t.Run("unknown revocation", func(t *testing.T) {
		h, seal := retain(t)
		h.ports.live = &seal
		h.root.withdrawErr = errors.New("lost reply")
		cmd := h.openCommand("next")
		cmd.ConnectorGeneration = "8"
		if _, err := h.openWith(cmd); !errors.Is(err, h.root.withdrawErr) {
			t.Fatal(err)
		}
		if log := h.calls.take(); countOf(log, "withdraw retained id-4") != 1 || countOf(log, "guard close") != 1 || slices.Contains(log, "publish*") {
			t.Fatal(log)
		}
		if len(h.service.recentOpens) != 2 || h.service.current != nil {
			t.Fatal("attempts or slot", len(h.service.recentOpens), h.service.current)
		}
		// A later Open which still reads it live asks one revocation more, and
		// never resumes it, though it names the same generation.
		if _, err := h.openWith(h.openCommand("later")); !errors.Is(err, h.root.withdrawErr) || h.service.current != nil {
			t.Fatal(err)
		}
		if log := h.calls.take(); countOf(log, "withdraw retained id-4") != 1 || countOf(log, "publish*") != 0 || countOf(log, "resume*") != 0 {
			t.Fatal(log)
		}
		h.root.withdrawErr = nil
		if _, err := h.openWith(h.openCommand("after")); err != nil || h.service.retained != nil {
			t.Fatal(err)
		}
		if log := h.calls.take(); countOf(log, "withdraw retained id-4") != 1 || countOf(log, "publish*") != 1 || countOf(log, "resume*") != 0 {
			t.Fatal(log)
		}
	})
	t.Run("unknown revocation that was written", func(t *testing.T) {
		h, seal := retain(t)
		h.ports.live = &seal
		h.root.withdrawErr = errors.New("lost reply")
		cmd := h.openCommand("next")
		cmd.ConnectorGeneration = "8"
		if _, err := h.openWith(cmd); !errors.Is(err, h.root.withdrawErr) {
			t.Fatal(err)
		}
		h.calls.take()
		// The read says so, and no Stop is needed.
		h.ports.live = nil
		if _, err := h.openWith(h.openCommand("later")); err != nil || h.service.retained != nil {
			t.Fatal(err)
		}
		if log := h.calls.take(); countOf(log, "withdraw retained id-4") != 0 || countOf(log, "publish*") != 1 {
			t.Fatal(log)
		}
	})
	// The identity is forgotten before Resume runs and the slot is installed,
	// so a failed Resume leaves the startup uncertain slot for its own Close
	// and never falls back to Publish or retains the participant again.
	t.Run("resume failure", func(t *testing.T) {
		h, seal := retain(t)
		h.ports.live = &seal
		h.ports.participant.resumeErr = errors.New("resume lost")
		if _, err := h.openWith(h.openCommand("next")); !errors.Is(err, h.ports.participant.resumeErr) {
			t.Fatal(err)
		}
		log := h.calls.take()
		if countOf(log, "resume*") != 1 || countOf(log, "publish*") != 0 || countOf(log, "guard close") != 1 || countOf(log, "withdraw retained id-4") != 0 {
			t.Fatal(log)
		}
		if h.service.retained != nil {
			t.Fatal("a failed resume kept the retained participant")
		}
		if slot := h.service.current; slot == nil || !slot.startupUncertain {
			t.Fatal("the failed resume did not leave its startup uncertain slot", slot)
		}
		if _, err := h.openWith(h.openCommand("again")); !refusal.Is(err, workspace.Unavailable()) {
			t.Fatal(err)
		}
		if log := h.calls.take(); countOf(log, "resume*") != 0 || countOf(log, "publish*") != 0 {
			t.Fatal("a second Open reached the owner", log)
		}
	})
	t.Run("resume", func(t *testing.T) {
		h, seal := retain(t)
		h.ports.live = &seal
		out, err := h.openWith(h.openCommand("next"))
		if err != nil || out.Opened.Execution.ParticipantID != "id-4" || out.Opened.Execution.SessionID != "id-1" || out.Opened.Execution.TurnID != "id-15" ||
			h.service.retained != nil {
			t.Fatal(out, err)
		}
		if log := h.calls.take(); !slices.Contains(log, "resume*") || slices.Contains(log, "publish*") || slices.Contains(log, "withdraw retained id-4") {
			t.Fatal(log)
		}
	})
}

// Use the real admission and participant seal. The owner double normally
// reports only the policy, which cannot match a participant on reconnect.
func keptSession(t *testing.T, client identity.Client, ordinary bool) *harness {
	t.Helper()
	h := newHarnessWith(t, func(d *Deps[parts]) {
		if client == identity.ClaudeLocal {
			localSession(d)
		}
	})
	h.ports.approval.Workspaces[0].RootIdentity.Inode = "10"
	first, err := h.openWith(h.openCommand("first"))
	if err != nil {
		t.Fatal(err)
	}
	launch := h.ports.launch
	grant, err := authority.Derive(launch.Approval, launch.Admission, h.clock.now)
	if err != nil {
		t.Fatal(err)
	}
	seal, err := authority.Create(*grant, launch.Participant)
	if err != nil {
		t.Fatal(err)
	}
	h.service.current.participant.Seal = seal.Clone()
	h.ports.live = seal
	h.binding = first.Opened.Endpoint.Binding
	if _, err := h.close("close", func(cmd *connector.CloseCommand) {
		cmd.Ordinary = ordinary
		cmd.OwnerStop = !ordinary
	}); err != nil {
		t.Fatal(err)
	}
	h.calls.take()
	return h
}

func changeApproval(h *harness, change string) {
	switch change {
	case "expiry":
		h.ports.approval.ExpiresAt = h.ports.approval.ExpiresAt.Add(time.Hour)
	case "folder evidence":
		h.ports.approval.Workspaces[0].RootIdentity.Inode = "11"
	case "narrower":
		h.ports.approval.Workspaces[0].Access = authority.ReadAccess
	case "disabled":
		h.ports.withdrawn = true
	case "revoked":
		h.ports.live = nil
	default:
		h.t.Fatal("unknown approval change", change)
	}
}

func TestReopenChecksTheLaunchApproval(t *testing.T) {
	for _, client := range []identity.Client{identity.ChatGPT, identity.ClaudeLocal} {
		t.Run(string(client), func(t *testing.T) {
			for _, change := range []string{"expiry", "folder evidence", "narrower", "disabled", "revoked"} {
				t.Run(change, func(t *testing.T) {
					h := keptSession(t, client, true)
					changeApproval(h, change)
					out, err := h.openWith(h.openCommand("second"))
					log := h.calls.take()
					if change == "disabled" {
						if !refusal.Is(err, workspace.Unavailable()) || countOf(log, "publish*")+countOf(log, "resume*") != 0 {
							t.Fatal("disabled approval admitted work", err, log)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					resumed := change == "expiry"
					if (out.Opened.Execution.ParticipantID == "id-4") != resumed ||
						countOf(log, "resume*") != boolInt(resumed) || countOf(log, "publish*") != boolInt(!resumed) ||
						countOf(log, "withdraw retained id-4") != boolInt(!resumed && change != "revoked") {
						t.Fatal("wrong participant decision", log)
					}
				})
			}
		})
	}
}

type commandGuard struct {
	closed bool
}

func (g *commandGuard) Close() {
	g.closed = true
}

func (g *commandGuard) WithConnectorCurrent(_ context.Context, params capabilityport.WithConnectorCurrentParams) error {
	inspect := params.Inspect

	return inspect(!g.closed)
}

func TestFailedTransportEndsFullCommandBeforeWithdrawalWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		slot := h.open("first")
		approval := h.ports.approval.Clone()
		approval.Commands = authority.FullCommands
		seal := slot.participant.Seal.Clone()
		seal.Grant.Commands = authority.FullCommands
		guard := &commandGuard{}
		slot.participant.background = &background{
			seal:     seal,
			approval: approval,
			guard:    guard,
			revoke:   guard,
			clock:    h.clock,
			journal: backgroundStore{authority.Snapshot{
				Participant: &seal,
				Approval:    &approval,
			}},
		}
		command := running{
			owner:    slot.participant.background,
			binding:  authority.Binding{ParticipantID: seal.ParticipantID},
			deadline: h.clock.Now().Add(time.Minute),
		}
		check := func() error {
			return command.WithSnapshot(t.Context(), repoport.WithSnapshotParams{
				ParticipantID: seal.ParticipantID,
				Inspect:       func(authority.Snapshot) error { return nil },
			})
		}
		if err := check(); err != nil {
			t.Fatal(err)
		}
		h.transport.closeErr = errors.New("transport failed")
		effects := busyGate(t, h)
		done := make(chan error, 1)
		go func() {
			_, err := h.close("close", nil)
			done <- err
		}()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatal("close finished before the gate wait", err)
		default:
		}
		during := check()
		effects.Unlock()
		if err := <-done; !errors.Is(err, h.transport.closeErr) || during == nil {
			t.Fatal("command kept its lease while withdrawal waited", during, err)
		}
	})
}
