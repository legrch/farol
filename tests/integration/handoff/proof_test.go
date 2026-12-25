//go:build darwin || linux

package handoff_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The journeys over what the host check of Codex proves: the controls it
// publishes and the work of a turn it can read.

// A Codex whose schema does not prove a further control has the action that needs
// it refused by name, and keeps the rest.
func TestAnUnprovenCodexHasWhatItCannotProveRefused(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	m.disconnect()
	m.controls = nil
	m.selectCodex(m.version)
	m.connect()
	m.refused("task.handoff.create", m.creating("goal"), "create-0", "TASK_CAPABILITY_UNAVAILABLE")
	m.reached(0, 0, 0, 0)

	m.disconnect()
	m.controls = []string{"message"}
	m.selectCodex(m.version)
	m.connect()
	made := m.create("create-1", "goal")
	m.refused("task.handoff.stop", stopping(made, "create-1"), "stop-1", "TASK_CAPABILITY_UNAVAILABLE")
	m.mutation("task.handoff.message", following(made, "create-1", "correction"), "message-1", "ok")
	m.reached(1, 1, 1, 0)
}

// Another Codex that proves less is refused by name while the proven one is there,
// and a failed check of it changes nothing: what was proven goes on working.
func TestAnotherCodexThatProvesLessTakesNoPlace(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	config := func() string {
		raw, err := os.ReadFile(m.at("state/config.json"))
		must(t, err)
		return string(raw)
	}
	other := m.executable + "-other"
	less := m.checked()
	less["executablePath"], less["selectedPath"], less["taskControls"] = other, other, map[string]any{}
	witness := map[string]any{"executablePath": other, "executableSha256": m.sha256, "baseSchemaSha256": less["schemaSha256"],
		"status": "unavailable", "code": "CODEX_HOST_HANDOFF_UNAVAILABLE"}
	less["taskSource"] = map[string]any{"handoff": witness, "followup": witness}
	// The connector runs, and goes on: what failed is no change to stop it for.
	failure := map[string]any{"failure": "unsupported", "version": "0.1.0", "selectedPath": other, "canonicalPath": other}
	if got := m.change("host.select-codex", "codexHostFailure", failure); got.Status != "done" || got.Code != nil || got.Stopped || got.Recorded {
		t.Fatal("over a running connector ", got.Status, " ", text(got.Code), got.Stopped, got.Recorded)
	}
	if got := m.change("host.verify-codex", "codexHostFailure", map[string]any{"failure": "unsupported", "selectedPath": m.executable}); got.Status != "refused" || text(got.Code) != "CONNECTOR_STOP_REQUIRED" {
		t.Fatal("the saved one over a running connector ", got.Status, " ", text(got.Code))
	}
	first := m.create("create-0", "goal")
	m.codex.finish(t, threadOf(first), "done")
	m.is(first, "create-0", "completed")
	m.disconnect()
	before := config()
	if got := m.change("host.select-codex", "codexHost", less); got.Status != "refused" || text(got.Code) != "CODEX_HOST_INCOMPATIBLE" {
		t.Fatal(got.Status, " ", text(got.Code))
	}
	m.decide("host.select-codex", "codexHostFailure", failure)
	if config() != before {
		t.Fatal("the settings were written")
	}
	m.connect()
	made := m.create("create-1", "goal")
	m.stops(made, "create-1", "stop-1", "ok")
	m.disconnect()
	less["missingPath"] = m.executable
	m.decide("host.select-codex", "codexHost", less)
	if config() == before {
		t.Fatal("a Codex that is gone was kept")
	}
}

// The proofs are saved nowhere. After a restart the task is followed, and nothing
// that needs a proof changes it until the desktop checked Codex again.
func TestAfterARestartAProofIsMeasuredAgain(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.restart("killed")
	m.connect()
	seen := m.is(made, "create-1", "running")
	if seen.Capabilities.Cancel || seen.Capabilities.Continue {
		t.Fatalf("capabilities %+v", seen.Capabilities)
	}
	m.refused("task.handoff.stop", stopping(made, "create-1"), "stop-1", "TASK_CAPABILITY_UNAVAILABLE")
	m.disconnect()
	m.selectCodex(m.version)
	m.connect()
	if stopped := m.stops(made, "create-1", "stop-2", "ok"); stopped.Receipt.State != "known" {
		t.Fatalf("stop %+v", stopped)
	}
	m.reached(1, 1, 0, 1)
}

// After a restart the engine holds no proof and says which Codex to check. The
// check the desktop makes by itself writes nothing to the settings, works while
// the connector runs and gives the actions back.
func TestTheDesktopsOwnCheckGivesTheActionsBack(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.codex.finish(t, threadOf(made), "done")
	m.is(made, "create-1", "completed")
	m.restart("killed")
	wanted := m.published(wire.SettingsDocumentPublish{})
	if wanted.Unproven == nil || wanted.Unproven.ExecutableSha256 != m.sha256 || wanted.Unproven.ExecutablePath != m.executable {
		t.Fatalf("wanted %+v", wanted.Unproven)
	}
	m.connect()
	m.refused("task.handoff.continue", following(made, "create-1", "next"), "continue-0", "TASK_CAPABILITY_UNAVAILABLE")
	proven := m.proves()
	if proven.Unproven != nil {
		t.Fatalf("still wanted %+v", proven.Unproven)
	}
	// A record of a check would say when it was made. The connector writes what it
	// saves elsewhere.
	if before, after := hosts(t, wanted), hosts(t, proven); before != after {
		t.Fatal("the check wrote ", before, " then ", after)
	}
	m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
	m.reached(1, 2, 0, 0)
}

// The desktop's check can end while a look is at Codex. It only adds proofs, so
// the look ends as it would have, at whichever of its requests it was. A change
// cannot be under way then: after a restart none is taken before the proofs.
func TestProofsThatArriveEndNoLookUnderWay(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	var steps []string
	for n, reached := 1, true; reached; n++ {
		// The restart forgets the proofs.
		m.restart("killed")
		m.connect()
		arrived, release := m.codex.holdNth(n)
		answer := m.chat.ask("task.handoff.status", wire.TaskHandoffStatusRequest{TaskId: made.TaskId}, "")
		var response *wire.Response
		select {
		case method := <-arrived:
			steps = append(steps, method)
			m.proves()
			release()
			response = <-answer
		case response = <-answer:
			reached = false
		}
		if response == nil || response.Result == nil || response.Result.Status != "ok" {
			t.Fatal("proofs at step ", n, " of ", steps, ": ", told(response))
		}
		if seen := read[wire.TaskHandoffStatus](t, "TaskHandoffStatus", *response.Result); !seen.Observed || seen.Row.Lifecycle != "running" {
			t.Fatalf("proofs at step %d of %v: %+v", n, steps, seen)
		}
	}
	if !slices.Contains(steps, "thread/turns/list") {
		t.Fatal("never held while the turn was read, only at ", steps)
	}
}

// hosts is what the settings of a state keep of the hosts.
func hosts(t *testing.T, state wire.SettingsDocumentState) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(text(state.Document))
	must(t, err)
	var saved struct{ NativeHosts json.RawMessage }
	must(t, json.Unmarshal(raw, &saved))
	if saved.NativeHosts == nil {
		t.Fatal("no hosts in ", string(raw))
	}
	return string(saved.NativeHosts)
}

// Without the right to control nothing is checked unless an earlier launch left a
// task that is not seen at its end, which its owner may have to stop.
func TestALaunchWithoutTheRightWantsACheckOnlyOverAnUnfinishedTask(t *testing.T) {
	t.Parallel()
	for name, finished := range map[string]bool{"unfinished": false, "finished": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			made := m.create("create-1", "goal")
			if finished {
				m.codex.finish(t, threadOf(made), "done")
				m.is(made, "create-1", "completed")
			}
			m.rights = ""
			m.restart("killed")
			state := m.published(wire.SettingsDocumentPublish{})
			if (state.Unproven != nil) == finished {
				t.Fatalf("wanted %+v", state.Unproven)
			}
			if !finished && m.proves().Unproven != nil {
				t.Fatal("still wanted")
			}
		})
	}
}

// A status with evidence reports the work of a turn that was seen to end, and none
// of a turn that runs.
func TestAStatusReportsTheWorkOfAnEndedTurn(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	asked := wire.TaskHandoffStatusRequest{TaskId: made.TaskId, IncludeEvidence: new(true)}
	evidence := func() wire.TaskHandoffStatus {
		return ok[wire.TaskHandoffStatus](m.chat, "task.handoff.status", "TaskHandoffStatus", asked, "")
	}
	m.codex.work(t, threadOf(made), m.project+"/notes.md")
	if seen := evidence(); text(seen.EvidenceState) != "turn_not_seen_ended" || seen.Evidence != nil {
		t.Fatalf("running %+v", seen)
	}
	m.codex.finish(t, threadOf(made), "done")
	m.is(made, "create-1", "completed")
	seen := evidence()
	if text(seen.EvidenceState) != "read" || seen.Evidence == nil {
		t.Fatalf("ended %+v %s", seen, text(seen.EvidenceState))
	}
	got := *seen.Evidence
	paths := []string{}
	for _, named := range got.ReportedPaths {
		paths = append(paths, named.Path)
	}
	if got.CommandCount != 1 || got.FileChangeCount != 1 || got.FailedFileChangeCount != 0 || len(got.ReportedCommands) != 1 ||
		got.ReportedCommands[0].ReportedExitCode == nil || *got.ReportedCommands[0].ReportedExitCode != 0 || !slices.Equal(paths, []string{"notes.md"}) {
		t.Fatalf("evidence %+v", got)
	}
}

// The approval is taken away while Codex answers the evidence read. Nothing of the
// turn is told; the next approval of the same route reads it again.
func TestWorkReadUnderAWithdrawnApprovalIsNotTold(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.codex.work(t, threadOf(made), m.project+"/notes.md")
	m.codex.finish(t, threadOf(made), "done")
	m.is(made, "create-1", "completed")
	asked := wire.TaskHandoffStatusRequest{TaskId: made.TaskId, IncludeEvidence: new(true)}
	last := m.withdraw("thread/items/list", "task.handoff.status", asked, "")
	if last != nil && last.Result != nil && (last.Result.Status == "ok" || last.Result.Data != nil) {
		t.Fatal("a caller without a route was told ", told(last))
	}
	m.restore()
	if seen := ok[wire.TaskHandoffStatus](m.chat, "task.handoff.status", "TaskHandoffStatus", asked, ""); text(seen.EvidenceState) != "read" || seen.Evidence == nil {
		t.Fatalf("approved again %+v %s", seen, text(seen.EvidenceState))
	}
	m.reached(1, 1, 0, 0)
}
