package engine

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// A relaunch of the app starts an engine that is told of nothing: what the owner
// took away and is not known as saved is held by the mark beside the settings.

// marked is the mark's text, empty where there is none or it holds nothing.
func (fx *fixture) marked(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.root, heldMark))
	if os.IsNotExist(err) || string(raw) == `{"version":1,"unknown":false,"reductions":[]}`+"\n" {
		return ""
	}
	must(t, err)
	return string(raw)
}

// relaunched is the next engine as a new run of the app starts it: asked to
// publish and told of no change without an answer.
func (fx *fixture) relaunched(t *testing.T) (*engine, wire.SettingsDocumentAnswer) {
	t.Helper()
	next := fx.start(t)
	answer := data[wire.SettingsDocumentAnswer](t, "SettingsDocumentAnswer",
		next.call("computer.settings.document.publish", wire.SettingsDocumentPublish{}, "publish-relaunched"))
	next.push(fx.standIn(t), false)
	return next, answer
}

// closed fails where anything is served, or not said to be withheld.
func closed(t *testing.T, answer wire.SettingsDocumentAnswer) {
	t.Helper()
	if answer.Status != "refused" || answer.State.Served != "none" || answer.State.Withheld == nil || !*answer.State.Withheld {
		t.Fatalf("served after a relaunch: %s %s, %+v", answer.Status, value(answer.Code), answer.State)
	}
}

// refusedRemoval is a profile whose folder was taken away by a change that the
// disk refused, with no engine left.
func refusedRemoval(t *testing.T) *fixture {
	t.Helper()
	fx := newFixture(t)
	faults := newDisk(t, fx)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	faults.arm(&saving, noSpace)
	refused := e.changed(e.ok("computer.authority.change", fx.takeAway(), "remove"))
	if _, fired := faults.disarm(); !fired || refused.Status == "done" || strings.HasSuffix(value(refused.Code), "HELD_UNTIL_RESTART") ||
		refused.State.Served != "none" || refused.State.Withheld == nil {
		t.Fatalf("the refused removal: %s %s, %+v", refused.Status, value(refused.Code), refused.State)
	}
	e.kill(t)
	return fx
}

// The removal stays in force after two relaunches. What settles it is the change
// made again or the owner's word for the saved settings, and nothing else.
func TestARefusedRemovalOutlivesRelaunches(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		does  func(*testing.T, *engine) wire.ComputerAuthorityChange
		ends  bool
		serve string
	}{
		"made again": {func(_ *testing.T, e *engine) wire.ComputerAuthorityChange { return e.fx.takeAway() }, true, "none"},
		"kept":       {func(*testing.T, *engine) wire.ComputerAuthorityChange { return keeping() }, true, "granted"},
		"a rename": {func(*testing.T, *engine) wire.ComputerAuthorityChange {
			return command("computer.rename", "rename", map[string]any{"name": "Studio"})
		}, false, "none"},
		"another folder": {func(t *testing.T, e *engine) wire.ComputerAuthorityChange {
			second := filepath.Join(e.fx.root, "second")
			must(t, os.Mkdir(second, 0o700))
			return e.addition(second, "read")
		}, false, "none"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := refusedRemoval(t)
			next, answer := fx.relaunched(t)
			closed(t, answer)
			next.end(t)
			next, answer = fx.relaunched(t)
			closed(t, answer)
			made := next.authority("settles", row.does(t, next))
			if (made.State.Withheld == nil) != row.ends || (fx.marked(t) == "") != row.ends {
				t.Fatalf("%+v, the mark %q", made.State, fx.marked(t))
			}
			next.kill(t)
			next, answer = fx.relaunched(t)
			if !row.ends {
				closed(t, answer)
			} else if answer.State.Withheld != nil || (answer.State.Served == "granted") != (row.serve == "granted") {
				t.Fatalf("after the hold ended: %s %s, %+v", answer.Status, value(answer.Code), answer.State)
			}
			next.end(t)
		})
	}
}

// routed is a profile that serves its folder and has a chosen Codex under a Task
// route, with no engine left.
func routed(t *testing.T, fx *fixture) {
	t.Helper()
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.authority("codex", fx.codexChoice(t))
	e.end(t)
	var file map[string]any
	must(t, json.Unmarshal(fx.saved(t), &file))
	hosts, computer := file["nativeHosts"].(map[string]any), file["computer"].(map[string]any)
	device, inode := identity(t, fx.workspace)
	hosts["taskRoute"] = map[string]any{
		"transport":         "codex-shared-proxy/v1",
		"socketPath":        filepath.Join(fx.home, "codex.sock"),
		"expectedCodexHome": filepath.Join(fx.home, "codex"),
		"workspaceId":       fx.folder,
		"projectId":         "00000000-0000-4000-8000-000000000009",
		"projectRoot":       fx.workspace,
		"projectIdentity": map[string]any{
			"device": strconv.FormatUint(device, 10),
			"inode":  strconv.FormatUint(inode, 10),
		},
		"gitCommonDirectory": filepath.Join(fx.workspace, ".git"),
		"execution": map[string]any{
			"sandbox":        "read-only",
			"approvalPolicy": "on-request",
		},
		"harness":            "codex",
		"computerGeneration": computer["generation"],
		"hostGeneration":     hosts["generation"],
		"approvedAt":         "2026-12-23T00:00:00.000Z",
		"expiresAt":          time.Now().Add(time.Hour).UnixMilli(),
	}
	raw, err := json.Marshal(file)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(fx.state, "config.json"), raw, 0o600))
}

// Another Codex file ends the Task route. Where the disk refuses that, the core
// withdraws the route in memory alone, and the mark still holds it for the next.
func TestARefusedChoiceOfAnotherCodexHoldsTheTaskRoute(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	faults := newDisk(t, fx)
	routed(t, fx)
	e, answer := fx.relaunched(t)
	if answer.State.Served != "granted" {
		t.Fatalf("the route is not served: %s %s, %+v", answer.Status, value(answer.Code), answer.State)
	}
	faults.arm(&saving, noSpace)
	refused := e.changed(e.ok("computer.authority.change", fx.codexAt(t, "another"), "another"))
	if _, fired := faults.disarm(); !fired || refused.Status == "done" {
		t.Fatalf("the refused choice: %s %s, %+v", refused.Status, value(refused.Code), refused.State)
	}
	e.kill(t)
	if fx.marked(t) == "" {
		t.Fatal("no mark holds the route")
	}
	next, answer := fx.relaunched(t)
	closed(t, answer)
	if made := next.authority("again", fx.codexAt(t, "another")); made.State.Withheld != nil || fx.marked(t) != "" {
		t.Fatalf("%+v, the mark %q", made.State, fx.marked(t))
	}
	next.end(t)
}

// The engine and the app are gone at any one step of the removal, from the click
// to the answer. From the mark on, the next start serves nothing of the folder:
// the mark holds it or the settings no longer grant it.
func TestARemovalKilledAtAnyStepIsNotServedByARelaunch(t *testing.T) {
	var steps []step
	if !t.Run("reference", func(t *testing.T) {
		fx := newFixture(t)
		faults := newDisk(t, fx)
		e := fx.start(t)
		e.approve(fx.workspace, "read")
		faults.arm(nil, failure{})
		e.authority("remove", fx.takeAway())
		steps, _ = faults.disarm()
		e.kill(t)
	}) {
		return
	}
	marked := -1
	var names []string
	for index, at := range steps {
		if at == (step{"rename", heldMark, 1}) {
			marked = index
		}
		names = append(names, at.String())
	}
	t.Logf("%d steps\n%s", len(steps), strings.Join(names, "\n"))
	if marked < 0 {
		t.Fatal("the removal raises no mark")
	}
	// Up to the mark's own rename nothing is stopped, withdrawn or saved.
	for _, at := range steps[:marked] {
		if at.file == "state/config.json" && at.kind != "open" || strings.HasPrefix(at.file, "state/go-core/computer/.computer-access-") {
			t.Error("before the mark:", at)
		}
	}
	together(t, 16, names, func(t *testing.T, index int) {
		fx := newFixture(t)
		killedAt(t, fx, steps[index], (*fixture).takeAway)
		marked := fx.marked(t) != ""
		next, answer := fx.relaunched(t)
		file, err := parsed(fx.saved(t))
		must(t, err)
		_, granted := file.access()[fx.folder]
		switch {
		case !granted:
			if answer.State.Withheld != nil {
				t.Errorf("withheld though it is saved: %+v", answer.State)
			}
		case marked:
			closed(t, answer)
		case index > indexOf(steps, step{"rename", heldMark, 1}):
			t.Errorf("neither marked nor saved: %+v", answer.State)
		}
		next.kill(t)
	})
}

func indexOf(steps []step, wanted step) int {
	for index, at := range steps {
		if at == wanted {
			return index
		}
	}
	return len(steps)
}

// One step of the mark's own fails. The change is saved all the same and that is
// the answer, and no later start withholds anything for it.
func TestAMarkTheDiskRefusesCostsNoSavedChange(t *testing.T) {
	t.Parallel()
	for _, at := range []step{
		{"create", "state/.resume-held.*.tmp", 1}, {"write", "state/.resume-held.*.tmp", 1},
		{"sync", "state/.resume-held.*.tmp", 1}, {"rename", heldMark, 1}, {"dirsync", "state", 1}, {"remove", heldMark, 1},
	} {
		for _, how := range ways(at) {
			t.Run(at.String()+" "+how.name, func(t *testing.T) {
				t.Parallel()
				fx := newFixture(t)
				faults := newDisk(t, fx)
				e := fx.start(t)
				e.approve(fx.workspace, "read")
				faults.arm(&at, how)
				made := e.changed(e.ok("computer.authority.change", fx.takeAway(), "remove"))
				if came, fired := faults.disarm(); !fired {
					t.Fatal("the step did not come:", came)
				}
				if made.Status != "done" || made.State.Withheld != nil {
					t.Fatalf("%s %s, %+v", made.Status, value(made.Code), made.State)
				}
				e.kill(t)
				next, answer := fx.relaunched(t)
				if answer.State.Withheld != nil || answer.State.Served == "granted" || fx.marked(t) != "" {
					t.Fatalf("%+v, the mark %q", answer.State, fx.marked(t))
				}
				next.end(t)
			})
		}
	}
}

// The owner uses the settings as they are and the disk does not remove the mark:
// the next start serves them all the same.
func TestTheOwnersWordOutlivesAMarkTheDiskKeeps(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]string{
		"known":   "",
		"unknown": "{",
	} {
		for _, how := range ways(step{"remove", heldMark, 1}) {
			t.Run(name+" "+how.name, func(t *testing.T) {
				t.Parallel()
				fx := refusedRemoval(t)
				if spoil != "" {
					must(t, os.WriteFile(filepath.Join(fx.root, heldMark), []byte(spoil), 0o600))
				}
				faults := newDisk(t, fx)
				next, answer := fx.relaunched(t)
				closed(t, answer)
				faults.arm(&step{"remove", heldMark, 1}, how)
				kept := next.changed(next.ok("computer.authority.change", keeping(), "keep"))
				if came, fired := faults.disarm(); !fired || kept.Status != "done" || kept.State.Withheld != nil || kept.State.Served != "granted" {
					t.Fatalf("%s %s, %+v; %v", kept.Status, value(kept.Code), kept.State, came)
				}
				next.kill(t)
				next, answer = fx.relaunched(t)
				if answer.Status != "done" || answer.State.Withheld != nil || answer.State.Served != "granted" {
					t.Fatalf("%s %s, %+v", answer.Status, value(answer.Code), answer.State)
				}
				next.end(t)
			})
		}
	}
}

// Neither the mark nor the change is written: the answer says that a restart may
// give the access back, and it does.
func TestARemovalThatIsNeitherSavedNorMarkedSaysSo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	must(t, os.Chmod(fx.state, 0o500))
	t.Cleanup(func() { _ = os.Chmod(fx.state, 0o700) })
	refused := e.changed(e.ok("computer.authority.change", fx.takeAway(), "remove"))
	must(t, os.Chmod(fx.state, 0o700))
	if refused.Status != "refused" || value(refused.Code) != "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART" || refused.State.Served != "none" {
		t.Fatalf("%s %s, %+v", refused.Status, value(refused.Code), refused.State)
	}
	e.kill(t)
	next, answer := fx.relaunched(t)
	if answer.Status != "done" || answer.State.Withheld != nil {
		t.Fatalf("%s %s, %+v", answer.Status, value(answer.Code), answer.State)
	}
	next.end(t)
}

// A narrowing of the file policy stops the running connector under an original
// Stop, whose settings cannot be written. The policy itself was never written, and
// the next start does not serve the wider one.
func TestANarrowingWhoseStopIsNotRecordedOutlivesARelaunch(t *testing.T) {
	t.Parallel()
	policy := func(policy string) wire.ComputerAuthorityChange {
		return command("computer.update-file-policy", "policy", map[string]any{"filePolicy": policy}, "filePolicy")
	}
	fx := newFixture(t)
	faults := newDisk(t, fx)
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.authority("widen", policy("approved-roots-v1"))
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	faults.arm(&saving, noSpace)
	made := e.changed(e.ok("computer.authority.change", policy(""), "narrow"))
	if came, fired := faults.disarm(); !fired || made.Status != "unknown" || made.Recorded || made.State.Withheld == nil || made.State.Served != "none" {
		t.Fatalf("%s %s, %+v; %v", made.Status, value(made.Code), made, came)
	}
	e.kill(t)
	if !strings.Contains(string(fx.saved(t)), `"approved-roots-v1"`) || fx.marked(t) == "" {
		t.Fatalf("the mark %q beside %s", fx.marked(t), fx.saved(t))
	}
	for range 2 {
		next, answer := fx.relaunched(t)
		closed(t, answer)
		next.kill(t)
	}
	next, _ := fx.relaunched(t)
	if again := next.authority("narrow-again", policy("")); again.State.Withheld != nil || fx.marked(t) != "" {
		t.Fatalf("%+v, the mark %q", again.State, fx.marked(t))
	}
	next.end(t)
}

// withdrawable reads a file through the connector that runs and the folder through the
// window, and answers a check that neither way is open any more. The Stop alone
// passes it: it closes the socket and refuses the listing while it restricts. That
// the publication was withdrawn is proven only by State.Served, which the callers
// read from each answer.
func (e *engine) withdrawable(t *testing.T) (ended func()) {
	t.Helper()
	c := e.joins()
	c.discover()
	c.read("notes.txt")
	c.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	shown := data[wire.SettingsDocumentState](t, "SettingsDocumentState",
		e.ok("computer.settings.document.next", wire.SettingsDocumentNext{
			After:          "0",
			DeadlineMillis: soon(time.Second),
		}, ""))
	if shown.Publication == nil {
		t.Fatalf("nothing is published: %+v", shown)
	}
	listing := wire.ComputerSettingsListRequest{
		Publication:  *shown.Publication,
		WorkspaceId:  e.fx.folder,
		RelativePath: ".",
	}
	e.ok("computer.settings.list", listing, "")
	return func() {
		t.Helper()
		if stream, err := net.Dial("unix", c.opened.Endpoint.SocketPath); err == nil {
			_ = stream.Close()
			t.Fatal("the connector still answers")
		}
		e.refused("computer.settings.list", listing, "")
	}
}

// The same narrowing where the disk takes neither the stopped settings nor the
// mark: the answer says that a restart may give the access back, and the next
// start knows nothing of the narrowing.
func TestANarrowingWhoseStopIsNeitherRecordedNorMarkedSaysSo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	t.Parallel()
	policy := func(policy string) wire.ComputerAuthorityChange {
		return command("computer.update-file-policy", "policy", map[string]any{"filePolicy": policy}, "filePolicy")
	}
	fx := newFixture(t)
	fx.write(t, "workspace/notes.txt", "kept\n")
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.authority("widen", policy("approved-roots-v1"))
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	ended := e.withdrawable(t)
	must(t, os.Chmod(fx.state, 0o500))
	t.Cleanup(func() { _ = os.Chmod(fx.state, 0o700) })
	made := e.changed(e.ok("computer.authority.change", policy(""), "narrow"))
	must(t, os.Chmod(fx.state, 0o700))
	if made.Status != "unknown" || value(made.Code) != "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART" || made.Recorded ||
		made.State.Withheld == nil || made.State.Served != "none" {
		t.Fatalf("%s %s, %+v", made.Status, value(made.Code), made)
	}
	// The Stop is not finished and restricts for as long as this engine lives.
	ended()
	e.kill(t)
	if !strings.Contains(string(fx.saved(t)), `"approved-roots-v1"`) || fx.marked(t) != "" {
		t.Fatalf("the mark %q beside %s", fx.marked(t), fx.saved(t))
	}
	next, answer := fx.relaunched(t)
	if answer.State.Withheld != nil {
		t.Fatalf("%s %s, %+v", answer.Status, value(answer.Code), answer.State)
	}
	next.kill(t)
}

// The same narrowing where the disk hangs under the mark instead: the answer does
// not wait for it and says the same. The mark that arrives late gives nothing
// back, and the next start holds what it names.
func TestANarrowingWhoseMarkHangsUnderAnUnrecordedStopSaysSo(t *testing.T) {
	t.Parallel()
	policy := func(policy string) wire.ComputerAuthorityChange {
		return command("computer.update-file-policy", "policy", map[string]any{"filePolicy": policy}, "filePolicy")
	}
	fx := newFixture(t)
	faults := newDisk(t, fx)
	fx.write(t, "workspace/notes.txt", "kept\n")
	client := fx.standIn(t)
	e := fx.start(t)
	e.approve(fx.workspace, "read")
	e.authority("widen", policy("approved-roots-v1"))
	e.push(client, false)
	e.choose(client)
	e.connects("connect")
	ended := e.withdrawable(t)
	faults.arm(&saving, noSpace)
	free := faults.hang(t, step{"rename", heldMark, 1})
	made := e.changed(e.ok("computer.authority.change", policy(""), "narrow"))
	if came, fired := faults.disarm(); !fired || made.Status != "unknown" || value(made.Code) != "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART" ||
		made.Recorded || made.State.Withheld == nil || made.State.Served != "none" {
		t.Fatalf("%s %s, %+v; %v", made.Status, value(made.Code), made, came)
	}
	ended()
	if fx.marked(t) != "" {
		t.Fatalf("the mark %q", fx.marked(t))
	}
	free()
	until(t, "the late mark", func() bool { return fx.marked(t) != "" })
	// Whatever becomes of another change over that Stop, its state says it.
	again := e.changed(e.ok("computer.authority.change", command("computer.rename", "rename", map[string]any{"name": "Studio"}), "rename"))
	if again.State.Withheld == nil || again.State.Served != "none" {
		t.Fatalf("%s %s, %+v", again.Status, value(again.Code), again.State)
	}
	ended()
	e.kill(t)
	next, answer := fx.relaunched(t)
	closed(t, answer)
	next.kill(t)
}

// Whatever the mark holds, Farol starts. One that is not read as it was written
// withholds everything until the owner's word.
func TestADamagedMarkHoldsAndNeverKeepsFarolFromStarting(t *testing.T) {
	t.Parallel()
	whole := refusedRemoval(t).marked(t)
	for name, text := range map[string]string{
		"empty": "",
		"cut":   whole[:len(whole)/2],
		"newer": strings.Replace(whole, `"version":1`, `"version":2`, 1),
		"noise": strings.Repeat("\x00", 64),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			e := fx.start(t)
			e.approve(fx.workspace, "read")
			e.stop(t)
			must(t, os.WriteFile(filepath.Join(fx.root, heldMark), []byte(text), 0o600))
			next, answer := fx.relaunched(t)
			closed(t, answer)
			if made := next.authority("keep", keeping()); made.State.Served != "granted" || made.State.Withheld != nil {
				t.Fatalf("%+v", made.State)
			}
			next.stop(t)
			next, answer = fx.relaunched(t)
			if answer.Status != "done" || answer.State.Served != "granted" {
				t.Fatalf("%s, %+v", strconv.Quote(value(answer.Code)), answer.State)
			}
			next.end(t)
		})
	}
}
