//go:build darwin || linux

package handoff_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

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
	m.controls, m.shared = nil, nil
	m.selectCodex(m.version)
	m.route(time.Hour)
	m.connect()
	// A start takes a server whose program proves every control.
	out := m.chat.call("task.handoff.create", m.creating("goal"), "create-0")
	if out.Status != "unavailable" || text(out.Code) != "CODEX_HOST_MESSAGE_UNAVAILABLE" {
		t.Fatal("create ", out.Status, " ", text(out.Code))
	}
	m.reached(0, 0, 0, 0)

	m.disconnect()
	m.controls, m.shared = []string{"message"}, []string{"message", "interrupt"}
	m.selectCodex(m.version)
	m.route(time.Hour)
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
	directory := filepath.Join(m.stand, "other")
	must(t, os.Mkdir(directory, 0700))
	other := filepath.Join(directory, "codex")
	script, err := os.ReadFile(m.executable)
	must(t, err)
	syscall.ForkLock.RLock()
	err = os.WriteFile(other, []byte(strings.ReplaceAll(string(script), "'"+m.stand+"'", "'"+directory+"'")), 0700)
	syscall.ForkLock.RUnlock()
	must(t, err)
	ran := func() bool {
		_, err := os.Stat(filepath.Join(directory, "checked"))
		return err == nil
	}
	// The connector runs, and goes on: no program runs beside it.
	if got := m.pick(other); got.Status != "refused" || text(got.Code) != "CONNECTOR_STOP_REQUIRED" || got.Stopped || got.Recorded || ran() {
		t.Fatal("over a running connector ", got.Status, " ", text(got.Code), got.Stopped, got.Recorded)
	}
	first := m.create("create-0", "goal")
	m.codex.finish(t, threadOf(first), "done")
	m.is(first, "create-0", "completed")
	m.disconnect()
	before := config()
	m.lay(directory, m.version, emptied("v2/ProjectListParams.json"))
	if got := m.pick(other); got.Status != "refused" || text(got.Code) != "CODEX_HOST_INCOMPATIBLE" || got.Codex != nil || !ran() {
		t.Fatal(got.Status, " ", text(got.Code))
	}
	m.lay(directory, m.version, emptied("v2/ThreadListParams.json"))
	if got := m.pick(other); got.Status != "done" || got.Codex == nil || text(got.Codex.Code) != "CODEX_HOST_INCOMPATIBLE" {
		t.Fatalf("%s %s %+v", got.Status, text(got.Code), got.Codex)
	}
	if config() != before {
		t.Fatal("the settings were written")
	}
	m.connect()
	made := m.create("create-1", "goal")
	m.stops(made, "create-1", "stop-1", "ok")
	m.disconnect()
	m.lay(directory, m.version, emptied("v2/ProjectListParams.json"))
	must(t, os.Remove(m.executable))
	if got := m.pick(other); got.Status != "done" || got.Codex == nil || got.Codex.Evidence == nil {
		t.Fatalf("over one that is gone: %s %s %+v", got.Status, text(got.Code), got.Codex)
	}
	if config() == before {
		t.Fatal("a Codex that is gone was kept")
	}
}

// The proofs are saved nowhere. After a restart the task is followed, and nothing
// that needs a proof changes it until Codex was checked again.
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

// After a restart the engine holds no proof and checks the chosen Codex by itself,
// which no desktop asks for. That writes nothing to the settings, works while the
// connector runs and gives the actions back. There is one check per engine.
func TestTheEnginesOwnCheckGivesTheActionsBack(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	m.codex.finish(t, threadOf(made), "done")
	m.is(made, "create-1", "completed")
	let, before := m.answers(), m.checks()
	m.restart("killed")
	// Published again while the check is under way.
	unproven := m.published(wire.SettingsDocumentPublish{})
	m.connect()
	m.refused("task.handoff.continue", following(made, "create-1", "next"), "continue-0", "TASK_CAPABILITY_UNAVAILABLE")
	proven := m.proves(let)
	// A record of a check would say when it was made. The connector writes what it
	// saves elsewhere.
	if before, after := hosts(t, unproven), hosts(t, proven); before != after {
		t.Fatal("the check wrote ", before, " then ", after)
	}
	m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
	m.disconnect()
	m.published(wire.SettingsDocumentPublish{})
	if ran := m.checks() - before; ran != 1 {
		t.Fatal("checks of one engine: ", ran)
	}
	m.reached(1, 2, 0, 0, 1)
}

// A proof that refuses in the engine's own check is a row of the operations log,
// and what the others prove is taken.
func TestTheEnginesOwnCheckLogsTheProofThatRefused(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	let := m.answers("v2/TurnInterruptParams.json")
	m.restart("killed")
	m.connect()
	m.proves(let)
	m.refused("task.handoff.stop", stopping(made, "create-1"), "stop-1", "TASK_CAPABILITY_UNAVAILABLE")
	m.codex.finish(t, threadOf(made), "done")
	m.is(made, "create-1", "completed")
	m.mutation("task.handoff.continue", following(made, "create-1", "next"), "continue-1", "ok")
	var rows []string
	must(t, filepath.WalkDir(m.at("state/operations"), func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		for line := range strings.Lines(string(raw)) {
			if strings.Contains(line, `"host.codex-`) {
				rows = append(rows, line)
			}
		}
		return err
	}))
	if len(rows) != 1 {
		t.Fatal("rows ", rows)
	}
	for _, said := range []string{`"host.codex-interrupt-schema"`, `"CODEX_HOST_SCHEMA_UNSAFE"`, `"refused"`, `"Codex"`} {
		if !strings.Contains(rows[0], said) {
			t.Error("the row lacks ", said, ": ", rows[0])
		}
	}
	if strings.Contains(rows[0], m.stand) {
		t.Error("the row names a path: ", rows[0])
	}
}

// The engine's own check can end while a look is at Codex. It only adds proofs, so
// the look ends as it would have, at whichever of its requests it was. A change
// cannot be under way then: after a restart none is taken before the proofs.
func TestProofsThatArriveEndNoLookUnderWay(t *testing.T) {
	t.Parallel()
	m := ready(t, control)
	made := m.create("create-1", "goal")
	var steps []string
	for n, reached := 1, true; reached; n++ {
		// The restart forgets the proofs.
		let := m.answers()
		m.restart("killed")
		m.connect()
		// Let the collector's opening read finish before counting the
		// foreground observation's requests.
		m.is(made, "create-1", "running")
		arrived, release := m.codex.holdNth(n)
		answer := m.chat.ask("task.handoff.status", wire.TaskHandoffStatusRequest{TaskId: made.TaskId}, "")
		var response *wire.Response
		select {
		case method := <-arrived:
			steps = append(steps, method)
			m.proves(let)
			release()
			response = <-answer
		case response = <-answer:
			reached = false
			let()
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
	var saved struct {
		NativeHosts json.RawMessage
	}
	must(t, json.Unmarshal(raw, &saved))
	if saved.NativeHosts == nil {
		t.Fatal("no hosts in ", string(raw))
	}
	return string(saved.NativeHosts)
}

// Without the right to control nothing is checked unless an earlier launch left a
// task that is not seen at its end, which its owner may have to stop.
func TestALaunchWithoutTheRightChecksOnlyOverAnUnfinishedTask(t *testing.T) {
	t.Parallel()
	for name, finished := range map[string]bool{
		"unfinished": false,
		"finished":   true,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := ready(t, control)
			made := m.create("create-1", "goal")
			if finished {
				m.codex.finish(t, threadOf(made), "done")
				m.is(made, "create-1", "completed")
			}
			m.rights = ""
			let, before := m.answers(), m.checks()
			m.restart("retired")
			if finished {
				let()
			} else {
				m.proves(let)
			}
			// The end of the engine waits for a check under way.
			m.engine.retire()
			if ran := m.checks() - before; (ran == 0) != finished {
				t.Fatal("checks ", ran)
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
	asked := wire.TaskHandoffStatusRequest{
		TaskId:          made.TaskId,
		IncludeEvidence: new(true),
	}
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
	asked := wire.TaskHandoffStatusRequest{
		TaskId:          made.TaskId,
		IncludeEvidence: new(true),
	}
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
