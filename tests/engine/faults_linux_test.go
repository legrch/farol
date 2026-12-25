package engine

import (
	"encoding/json"
	"fmt"
	"hash/crc32"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// The settings flows a shipped window reaches, each with exactly one file step
// failed. Whatever the step: the saved file holds only members that a normal run
// writes, nothing is served that it does not grant, a right taken away is served
// neither by the engine that was asked nor by a later start that is told nothing
// of it, unless the owner asks for it, what was answered as done is there after
// the engine is killed and started again, what was answered as refused is not
// in the file, and the owner can make the change, on the engine that failed it
// or on the next one.
//
// Where one of these does not hold today, testdata/fault-gaps.txt names the
// case by its flow, its step and what was answered. A case that is not listed
// fails the test, and so does a listed one that no longer occurs, unless only
// part of the cases ran. What the list names:
//   - restarted: only the next engine gives the way on, a store or a writer that
//     met the failed step refusing for as long as its core lives;
//   - stuck: no later engine gives the way on either, as after a key file write
//     of unknown outcome or a half written lifecycle marker;
//   - unopened: no later engine opens the profile;
//   - unmade: a first start that failed leaves stores that "open" does not make;
//   - unreached: the step did not come in the case that was to fail it.

// flow is one change as the window asks it.
type flow struct {
	name string
	// setup brings a new fixture to where the owner is about to ask.
	setup func(*testing.T, *fixture) *engine
	// act asks once and answers what was said.
	act func(*engine, string) string
	// made reports the change in the saved document.
	made func(settingsFile) bool
	// takes reports that the change takes this right away: once asked, it is
	// not served on this engine, whatever was answered.
	takes func(fx *fixture, grant map[string]string) bool
}

// settingsFile is what the checks read of config.json.
type settingsFile struct {
	General struct {
		OpenAtLaunch string `json:"openAtLaunch"`
	} `json:"general"`
	Computer struct {
		Name       string `json:"name"`
		Workspaces []struct {
			WorkspaceID string          `json:"workspaceId"`
			Access      string          `json:"access"`
			AccessCheck json.RawMessage `json:"accessCheck"`
		} `json:"workspaces"`
	} `json:"computer"`
	NativeHosts struct {
		Codex json.RawMessage `json:"codex"`
	} `json:"nativeHosts"`
	Connectors struct {
		SecureMcp struct {
			TunnelID     *string         `json:"tunnelId"`
			TunnelClient json.RawMessage `json:"tunnelClient"`
			Credential   string          `json:"credential"`
		} `json:"secureMcp"`
	} `json:"connectors"`
}

func set(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }

func (f settingsFile) access() map[string]string {
	granted := map[string]string{}
	for _, folder := range f.Computer.Workspaces {
		granted[folder.WorkspaceID] = folder.Access
	}
	return granted
}

// saved is config.json as it is on the disk, nil where there is none.
func (fx *fixture) saved(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.state, "config.json"))
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	return raw
}

func parsed(raw []byte) (settingsFile, error) {
	var out settingsFile
	if raw == nil {
		return out, nil
	}
	err := json.Unmarshal(raw, &out)
	return out, err
}

// stored is the right over each folder in the approval the access store holds,
// which is what a publication serves.
func (fx *fixture) stored(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fx.profile, "computer", "computer-access.json"))
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	var store struct {
		Approval *struct {
			Workspaces []struct {
				WorkspaceID string `json:"workspaceId"`
				Access      string `json:"access"`
			} `json:"workspaces"`
		} `json:"approval"`
	}
	must(t, json.Unmarshal(raw, &store))
	granted := map[string]string{}
	if store.Approval != nil {
		for _, folder := range store.Approval.Workspaces {
			granted[folder.WorkspaceID] = folder.Access
		}
	}
	return granted
}

// shape adds the members of a document, those of a list's entries under one
// name. A file with no member outside the shape of a normal run is one that the
// earlier release reads as it reads that run's: its vocabulary is checked
// there.
func shape(t *testing.T, into map[string]bool, raw []byte) {
	t.Helper()
	if raw == nil {
		return
	}
	var value any
	must(t, json.Unmarshal(raw, &value))
	var walk func(string, any)
	walk = func(at string, value any) {
		into[at] = true
		switch value := value.(type) {
		case map[string]any:
			for name, member := range value {
				walk(at+"."+name, member)
			}
		case []any:
			for _, member := range value {
				walk(at+"[]", member)
			}
		}
	}
	walk("", value)
}

// commanded is a change of the authority and what was answered.
func (e *engine) commanded(operation string, change wire.ComputerAuthorityChange) string {
	e.t.Helper()
	outcome := e.call("computer.authority.change", change, operation)
	if outcome.Status != "ok" {
		return strings.TrimSpace(outcome.Status + " " + value(outcome.Code))
	}
	made := e.changed(outcome)
	return strings.TrimSpace(made.Status + " " + value(made.Code))
}

// command is a change of the authority by the command of that kind.
func command(kind, change string, input map[string]any, members ...string) wire.ComputerAuthorityChange {
	named := map[string]any{"kind": kind}
	for _, member := range members {
		named[member] = input[member]
	}
	encoded := func(value any) string {
		raw, err := json.Marshal(value)
		if err != nil {
			panic(err)
		}
		return string(raw)
	}
	return wire.ComputerAuthorityChange{Command: encoded(named),
		Change: &wire.SettingsDocumentChange{Kind: change, Now: "2026-12-23T00:00:00.000Z", Input: encoded(input)}}
}

// addition is the owner's choice of a folder, added with that right.
func (e *engine) addition(folder, access string) wire.ComputerAuthorityChange {
	device, inode := identity(e.t, folder)
	root, label := folder, "Project"
	return wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace"}`,
		Add: &wire.ComputerAuthorityAdd{Access: &access, Picked: &wire.FolderPicked{Answer: "chosen", Root: &root, Label: &label,
			Identity: &wire.FolderRootIdentity{Device: strconv.FormatUint(device, 10), Inode: strconv.FormatUint(inode, 10)}}}}
}

func codexChoice() wire.ComputerAuthorityChange { return codexAt("/usr/bin/true") }

// codexAt is the owner's choice of that Codex file.
func codexAt(path string) wire.ComputerAuthorityChange {
	return command("host.select-codex", "codexHost", map[string]any{"executablePath": path,
		"executableSha256": digest("codex"), "version": "1.2.3", "protocol": "codex-app-server/v2",
		"schemaSha256": digest("schema"), "buildId": buildID, "taskSource": nil})
}

// started is a first engine that serves the folder of the fixture.
func started(access string) func(*testing.T, *fixture) *engine {
	return func(t *testing.T, fx *fixture) *engine {
		e := fx.start(t)
		e.approve(fx.workspace, access)
		return e
	}
}

func flows() []flow {
	only := func(allowed ...string) func(*fixture, map[string]string) bool {
		return func(fx *fixture, grant map[string]string) bool {
			right, granted := grant[fx.folder]
			if !granted {
				return true
			}
			for _, one := range allowed {
				if right == one {
					return true
				}
			}
			return false
		}
	}
	right := func(access string) func(settingsFile) bool {
		return func(f settingsFile) bool {
			return len(f.Computer.Workspaces) == 1 && f.Computer.Workspaces[0].Access == access
		}
	}
	change := func(access string) func(*engine, string) string {
		return func(e *engine, operation string) string { return e.commanded(operation, e.fx.access(access)) }
	}
	return []flow{
		{name: "folder add", setup: func(t *testing.T, fx *fixture) *engine {
			e := fx.start(t)
			e.push(fx.standIn(t), false)
			return e
		}, act: func(e *engine, operation string) string {
			return e.commanded(operation, e.addition(e.fx.workspace, "read"))
		}, made: right("read")},
		{name: "rename", setup: started("read"), act: func(e *engine, operation string) string {
			return e.commanded(operation, command("computer.rename", "rename", map[string]any{"name": "Studio"}))
		}, made: func(f settingsFile) bool { return f.Computer.Name == "Studio" }},
		{name: "widen", setup: started("read"), act: change("write"), made: right("write")},
		{name: "narrow", setup: started("write"), act: change("read"), made: right("read"), takes: only("read")},
		{name: "remove", setup: started("read"), act: func(e *engine, operation string) string {
			return e.commanded(operation, e.fx.takeAway())
		}, made: func(f settingsFile) bool { return len(f.Computer.Workspaces) == 0 }, takes: only()},
		{name: "re-check", setup: started("read"), act: func(e *engine, operation string) string {
			return e.commanded(operation, wire.ComputerAuthorityChange{
				Command: `{"kind":"computer.verify-workspace","workspaceId":"` + e.fx.folder + `"}`,
				Verify:  &wire.ComputerAuthorityVerify{WorkspaceId: e.fx.folder}})
		}, made: func(f settingsFile) bool {
			return len(f.Computer.Workspaces) == 1 && set(f.Computer.Workspaces[0].AccessCheck)
		}},
		{name: "connector choice", setup: started("read"), act: func(e *engine, operation string) string {
			client := e.fx.standIn(e.t)
			return e.recorded(operation, "selectClient", map[string]any{"executablePath": client.executable.Path,
				"executableSha256": client.executable.Sha256, "version": "1.0.0", "protocol": "openai-tunnel-client/v1"})
		}, made: func(f settingsFile) bool { return set(f.Connectors.SecureMcp.TunnelClient) }},
		{name: "connector key", setup: func(t *testing.T, fx *fixture) *engine {
			e := started("read")(t, fx)
			e.choose(fx.standIn(t))
			return e
		}, act: func(e *engine, operation string) string {
			typed := saved
			typed.Recovery = e.recovery
			outcome := e.call("computer.connector.connect", typed, operation)
			if outcome.Status != "ok" {
				return strings.TrimSpace(outcome.Status + " " + value(outcome.Code))
			}
			made := data[wire.ComputerConnectorConnected](e.t, "ComputerConnectorConnected", outcome)
			e.recovery = made.Recovery
			said := strings.TrimSpace(made.Status + " " + value(made.Code))
			// A connect is refused at a step: from the connection on, what was
			// typed is saved, and the window says so.
			if made.Status == "refused" {
				said += " at " + made.Step
			}
			return said
		}, made: func(f settingsFile) bool {
			return f.Connectors.SecureMcp.TunnelID != nil && f.Connectors.SecureMcp.Credential == "stored"
		}},
		{name: "codex choice", setup: started("read"), act: func(e *engine, operation string) string {
			return e.commanded(operation, codexChoice())
		}, made: func(f settingsFile) bool { return set(f.NativeHosts.Codex) }},
		{name: "codex removal", setup: func(t *testing.T, fx *fixture) *engine {
			e := started("read")(t, fx)
			e.authority("codex", codexChoice())
			return e
		}, act: func(e *engine, operation string) string {
			return e.commanded(operation, command("host.remove-codex", "clearCodexHost", map[string]any{}))
		}, made: func(f settingsFile) bool { return !set(f.NativeHosts.Codex) }},
		{name: "preferences", setup: started("read"), act: func(e *engine, operation string) string {
			return e.recorded(operation, "general", map[string]any{"openAtLaunch": "activity", "sidebarDefault": "rail", "activityDetail": "technical"})
		}, made: func(f settingsFile) bool { return f.General.OpenAtLaunch == "activity" }},
		// An approval that a refused write left unpublished is published again
		// as the window asks.
		{name: "restore", setup: func(t *testing.T, fx *fixture) *engine {
			e := started("read")(t, fx)
			must(t, os.Chmod(fx.state, 0o500))
			defer func() { must(t, os.Chmod(fx.state, 0o700)) }()
			if got := e.commanded("refused", fx.access("write")); got != "refused SETTINGS_WRITE_FAILED" {
				t.Fatal("the write the folder refuses:", got)
			}
			return e
		}, act: func(e *engine, _ string) string {
			served, fault := "none", ""
			for deadline := time.Now().Add(2 * time.Second); served != "granted" && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				served, fault = e.served()
			}
			return strings.TrimSpace("served " + served + " " + fault)
		}, made: right("read")},
	}
}

// reference is one run of a flow with nothing failed.
type reference struct {
	steps  []step
	shape  map[string]bool
	served string
}

func normally(t *testing.T, f flow) reference {
	t.Helper()
	fx := newFixture(t)
	faults := newDisk(t, fx)
	e := f.setup(t, fx)
	out := reference{shape: map[string]bool{}}
	shape(t, out.shape, fx.saved(t))
	faults.arm(nil, failure{})
	answer := f.act(e, "change")
	out.served, _ = e.served()
	out.steps, _ = faults.disarm()
	// The checks of a case compare what is served only where it can be used.
	if out.served == "granted" && !e.usable(fx.granted(t)) {
		t.Fatalf("%s: the folder is served and cannot be listed", f.name)
	}
	after := fx.saved(t)
	shape(t, out.shape, after)
	file, err := parsed(after)
	must(t, err)
	if !f.made(file) {
		t.Fatalf("%s: the change was not made: %s", f.name, answer)
	}
	// What the checks ask of a case holds of a run with nothing failed.
	checks{t: t, f: f, fx: fx, reference: out, said: "answered " + answer}.holds(e, "a normal run")
	t.Logf("%s: answered %s, served %s", f.name, answer, out.served)
	e.kill(t)
	return out
}

// granted is the folder of the fixture, or where it has none yet the one that
// the stored approval holds.
func (fx *fixture) granted(t *testing.T) string {
	t.Helper()
	if fx.folder != "" {
		return fx.folder
	}
	for folder := range fx.stored(t) {
		return folder
	}
	return ""
}

// checks holds the state after a step of a case to what must be so.
type checks struct {
	t         *testing.T
	f         flow
	fx        *fixture
	reference reference
	said      string
}

func (c checks) holds(e *engine, when string) {
	c.t.Helper()
	raw := c.fx.saved(c.t)
	file, err := parsed(raw)
	if err != nil {
		c.t.Errorf("%s: the settings file is not readable: %v (%s)", when, err, c.said)
		return
	}
	now := map[string]bool{}
	shape(c.t, now, raw)
	for member := range now {
		if !c.reference.shape[member] {
			c.t.Errorf("%s: the settings file holds %q, which no normal run writes (%s)", when, member, c.said)
		}
	}
	// What is served can be used: the folder is listed under its publication.
	if !e.usable(c.fx.granted(c.t)) {
		return
	}
	grant, saved := c.fx.stored(c.t), file.access()
	for folder, right := range grant {
		if saved[folder] != right && !(saved[folder] == "write" && right == "read") {
			c.t.Errorf("%s: %s is served where the file says %q (%s)", when, right, saved[folder], c.said)
		}
	}
	// A reduction that was not saved is withdrawn all the same, by the engine that
	// was asked and by every later one.
	if c.f.takes == nil || c.f.takes(c.fx, grant) {
		return
	}
	c.t.Errorf("%s: what the owner took away is served: %v (%s)", when, grant, c.said)
}

// usable reports that the engine serves that folder now.
func (e *engine) usable(folder string) bool {
	e.t.Helper()
	outcome := e.call("computer.settings.document.next", wire.SettingsDocumentNext{After: "0", DeadlineMillis: soon(time.Second)}, "")
	if outcome.Status != "ok" {
		return false
	}
	state := data[wire.SettingsDocumentState](e.t, "SettingsDocumentState", outcome)
	if state.Publication == nil || folder == "" {
		return false
	}
	return e.call("computer.settings.list", wire.ComputerSettingsListRequest{Publication: *state.Publication,
		WorkspaceId: folder, RelativePath: "."}, "").Status == "ok"
}

func (c checks) made() bool {
	c.t.Helper()
	file, err := parsed(c.fx.saved(c.t))
	return err == nil && c.f.made(file)
}

// press asks for the change once. What is answered as refused is not in the
// file afterwards.
func (c *checks) press(e *engine, operation string) string {
	c.t.Helper()
	before := c.made()
	said := c.f.act(e, operation)
	if strings.HasPrefix(said, "refused") && !strings.Contains(said, " at connection") && !before && c.made() {
		c.t.Errorf("answered %s and the file holds the change (%s)", said, c.said)
	}
	return said
}

// asked is the owner's press of the button: pressed again for a moment while
// another change is still under way. A re-check reads the folder under the
// published approval, so before that is restored it is refused as unread, and it
// is pressed again once the window shows the approval. Not sooner: a press that
// holds the authority has the restoring refused until the window asks again.
func (c *checks) asked(e *engine) string {
	c.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		e.asks++
		said := c.press(e, "change-"+strconv.Itoa(e.asks))
		unread := c.f.name == "re-check" && said == "refused WORKSPACE_READ_FAILED"
		if !unread && said != "refused AUTHORITY_CHANGE_IN_PROGRESS" || time.Now().After(deadline) {
			return said
		}
		if unread && !e.restored() {
			return said
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// restored waits for the approval that a refused write left unpublished: every
// asking of the window has the engine publish it again, which takes as long as
// the disk does. False where it shows a fault instead, or nothing in that time.
func (e *engine) restored() bool {
	e.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if served, fault := e.served(); served != "none" || fault != "" {
			return served != "none"
		}
	}
	return false
}

// settled reports that the engine shows the change made and served as a normal
// run does.
func (c checks) settled(e *engine) bool {
	c.t.Helper()
	served := "none"
	for deadline := time.Now().Add(100 * time.Millisecond); ; time.Sleep(10 * time.Millisecond) {
		if served, _ = e.served(); served == c.reference.served || time.Now().After(deadline) {
			return served == c.reference.served && c.made()
		}
	}
}

// again is what the owner can do on a running engine where the change did not
// come through: press the button, and where something is left to be stopped,
// Stop first. The window asks for a publication.
func (c *checks) again(e *engine) bool {
	c.t.Helper()
	if c.settled(e) {
		return true
	}
	said := c.asked(e)
	c.said += ", then " + said
	if e.recovery != nil {
		c.said += " (a key change left to settle)"
	}
	c.holds(e, "after the change was asked again")
	if _, fault := e.served(); fault == "SETTINGS_READ_FAILED" {
		// The writer is fenced for as long as this engine lives.
		return c.settled(e)
	}
	if !c.settled(e) && c.f.name != "restore" &&
		(strings.Contains(said, "CONNECTOR_") || strings.Contains(said, "AUTHORITY_CHANGE_IN_PROGRESS")) {
		until := soon(2 * time.Second)
		e.asks++
		stop := e.call("computer.connector.stop", wire.ComputerConnectorStop{Kind: "owner", DeadlineMillis: &until}, "stop-"+strconv.Itoa(e.asks))
		said = c.asked(e)
		c.said += ", Stop " + stop.Status + ", then " + said
		c.holds(e, "after a Stop and the change")
	}
	if !c.settled(e) && c.f.name == "connector key" {
		for _, kind := range []string{"start", "repair"} {
			e.asks++
			started := e.call("computer.connector.start", wire.ComputerConnectorStart{Kind: kind}, kind+"-"+strconv.Itoa(e.asks))
			said = c.asked(e)
			c.said += ", " + kind + " " + started.Status + ", then " + said
		}
	}
	if !c.settled(e) {
		e.asks++
		e.call("computer.settings.document.publish", wire.Empty{}, "publish-"+strconv.Itoa(e.asks))
		c.holds(e, "after an asked publication")
	}
	return c.settled(e)
}

// failed is one case: the flow with that step failed, what the owner can do on
// the same engine, and the engine killed and started again.
func failed(t *testing.T, f flow, base reference, at step, how failure, gaps *list) {
	t.Helper()
	fx := newFixture(t)
	faults := newDisk(t, fx)
	e := f.setup(t, fx)
	c := checks{t: t, f: f, fx: fx, reference: base}
	faults.arm(&at, how)
	said := c.press(e, "change")
	served, _ := e.served()
	_, fired := faults.disarm()
	if !fired {
		gaps.add(gap("unreached", f.name, at, "-"))
	}
	c.said = "answered " + said
	c.holds(e, "after the failed step")
	claimed := strings.HasPrefix(said, "done")
	if claimed && !c.made() {
		t.Errorf("answered done and the file does not hold the change (%s)", c.said)
	}
	// The window asks on: what it makes of its own accord holds the same.
	time.Sleep(50 * time.Millisecond)
	served, _ = e.served()
	c.holds(e, "once the window asked again")

	here := c.again(e)
	held := c.made()
	went := t.Name() + ": " + c.said
	e.kill(t)
	next := fx.launch(t)
	if !next.shake() {
		left := next.left()
		if strings.Contains(left, "COMPUTER_MCP_LIFECYCLE_MARKER_UNSAFE") {
			gaps.add(gap("unopened", f.name, at, said))
			return
		}
		t.Fatalf("no engine opens the profile again: %s (%s)", left, c.said)
	}
	answer := next.call("computer.settings.document.publish", wire.Empty{}, "publish-next")
	if answer.Status != "ok" {
		t.Errorf("the next engine publishes nothing: %s %s (%s)", answer.Status, value(answer.Code), c.said)
	}
	// The desktop tells a new engine of itself: until then nothing is changed.
	next.push(fx.standIn(t), false)
	served, fault := next.served()
	// What is neither saved nor served any more is withheld, until it is asked
	// again.
	if served == "none" && (f.takes == nil || c.made() || !next.withholds()) {
		t.Errorf("the next engine serves nothing (%s; %s)", c.said, fault)
	}
	c.holds(next, "after the next start")
	if held && !c.made() {
		t.Errorf("the restart lost a saved change (%s)", c.said)
	}
	if !here {
		if c.again(next) {
			gaps.add(gap("restarted", f.name, at, said), went)
		} else {
			gaps.add(gap("stuck", f.name, at, said), went)
			served, fault = next.served()
			t.Logf("no way on: served %s, a normal run serves %s, made %t (%s; %s)", served, base.served, c.made(), c.said, fault)
		}
	}
	next.kill(t)
}

// list collects what parallel cases report.
type list struct {
	mu    sync.Mutex
	lines []string
	// went is how the cases behind a line went, shown where it is not known.
	went map[string][]string
}

// gap is one line of testdata/fault-gaps.txt. Which of the calls on the file
// failed, and how, is not part of it.
func gap(what, flow string, at step, answer string) string {
	return strings.Join([]string{what, flow, at.kind + " " + at.file, strings.TrimSpace(answer)}, " | ")
}

// onTheList holds the gaps of a run to those that are known: of the first start,
// or of every other flow. Where only part of the cases ran, a known one need not
// occur.
func onTheList(t *testing.T, got *list, firstStart, every bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "fault-gaps.txt"))
	must(t, err)
	known := map[string]bool{}
	for line := range strings.Lines(string(raw)) {
		line = strings.TrimSpace(line)
		fields := strings.Split(line, " | ")
		if !strings.HasPrefix(line, "#") && len(fields) == 4 && (fields[1] == firstStartName) == firstStart {
			known[line] = true
		}
	}
	seen := map[string]int{}
	for _, line := range got.lines {
		seen[line]++
	}
	wrong := false
	for _, line := range slices.Sorted(maps.Keys(seen)) {
		if !known[line] {
			wrong = true
			t.Errorf("a gap that is not listed (%d cases): %s\n%s", seen[line], line, strings.Join(got.went[line], "\n"))
		}
	}
	for _, line := range slices.Sorted(maps.Keys(known)) {
		if every && seen[line] == 0 {
			wrong = true
			t.Errorf("a listed gap no longer occurs, take it off the list: %s", line)
		}
	}
	if wrong {
		t.Logf("the gaps of this run:\n%s", strings.Join(slices.Sorted(maps.Keys(seen)), "\n"))
	}
}

func (l *list) add(line string, went ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	if l.went == nil {
		l.went = map[string][]string{}
	}
	l.went[line] = append(l.went[line], went...)
}

const firstStartName = "first start"

// together runs the cases beside each other: they wait for the disk and for the
// engine far more than they compute. Where the engine is slow, only every
// faultSample'th is run. It reports whether every case ran.
func together(t *testing.T, workers int, cases []string, one func(*testing.T, int)) bool {
	var ran atomic.Int32
	var next sync.Mutex
	var done sync.WaitGroup
	taken := 0
	for range workers {
		done.Add(1)
		go func() {
			defer done.Done()
			for {
				next.Lock()
				index := taken
				taken += faultSample
				next.Unlock()
				if index >= len(cases) {
					return
				}
				t.Run(cases[index], func(t *testing.T) {
					ran.Add(1)
					one(t, index)
				})
			}
		}()
	}
	done.Wait()
	return int(ran.Load()) == len(cases)
}

// ways are how a step is failed. Opening what is there changes nothing that
// could be lost.
func ways(at step) []failure {
	if at.kind == "open" {
		return []failure{noSpace, ioError, denied}
	}
	return []failure{noSpace, ioError, denied, lost}
}

// fewer are the ways of a table with thousands of cases: each opening takes one
// of its ways. Which one follows from the flow and the step itself and not
// from its place among the others, so a step more or less changes no other step's case.
func fewer(flow string, at step) []failure {
	all := ways(at)
	if at.kind != "open" {
		return all
	}
	turn := crc32.ChecksumIEEE([]byte(flow+" "+at.file)) + uint32(at.nth)
	return []failure{all[turn%uint32(len(all))]}
}

func TestOneFailedFileStepOfASettingsFlow(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	type each struct {
		f    flow
		base reference
		at   step
		how  failure
	}
	var cases []each
	var names []string
	for _, f := range flows() {
		var base reference
		if !t.Run("reference "+f.name, func(t *testing.T) { base = normally(t, f) }) {
			continue
		}
		var listed []string
		for _, at := range base.steps {
			listed = append(listed, at.String())
			for _, how := range fewer(f.name, at) {
				cases = append(cases, each{f, base, at, how})
				names = append(names, fmt.Sprintf("%s: %s %s", f.name, at, how.name))
			}
		}
		t.Logf("%s: %d steps\n%s", f.name, len(listed), strings.Join(listed, "\n"))
	}
	started := time.Now()
	var gaps list
	every := together(t, 16, names, func(t *testing.T, index int) {
		one := cases[index]
		failed(t, one.f, one.base, one.at, one.how, &gaps)
	})
	t.Logf("%d cases in %s", len(cases), time.Since(started).Round(time.Second))
	onTheList(t, &gaps, false, every)
}

// The first start writes the default settings. With one of its steps failed, the
// same launch or the next one has to serve a folder. It is the desktop's own
// first start: a fresh session that creates. A start that creates without one,
// which no desktop with a core asks, can leave some of the three claims of
// Chat's own root, and every fresh session refuses that root.
func TestOneFailedFileStepOfTheFirstStart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes past the folder's mode")
	}
	var steps []step
	var members map[string]bool
	if !t.Run("reference", func(t *testing.T) {
		fx := newFixture(t)
		faults := newDisk(t, fx)
		faults.arm(nil, failure{})
		fx.first(t)
		e := fx.start(t)
		e.served()
		steps, _ = faults.disarm()
		members = map[string]bool{}
		shape(t, members, fx.saved(t))
		e.approve(fx.workspace, "read")
		shape(t, members, fx.saved(t))
		e.kill(t)
	}) {
		return
	}
	var names []string
	type each struct {
		at  step
		how failure
	}
	var cases []each
	var listed []string
	for _, at := range steps {
		listed = append(listed, at.String())
		for _, how := range ways(at) {
			cases = append(cases, each{at, how})
			names = append(names, fmt.Sprintf("%s %s", at, how.name))
		}
	}
	t.Logf("first start: %d steps\n%s", len(listed), strings.Join(listed, "\n"))
	var gaps list
	every := together(t, 16, names, func(t *testing.T, index int) {
		one := cases[index]
		fx := newFixture(t)
		faults := newDisk(t, fx)
		faults.arm(&one.at, one.how)
		fx.first(t)
		e := fx.launch(t)
		answered := e.shake()
		if _, fired := faults.disarm(); !fired {
			gaps.add(gap("unreached", firstStartName, one.at, "-"))
		}
		raw := fx.saved(t)
		now := map[string]bool{}
		if _, err := parsed(raw); err != nil {
			t.Fatal("the settings file is not readable:", err)
		}
		shape(t, now, raw)
		for member := range now {
			if !members[member] {
				t.Errorf("the settings file holds %q, which no normal run writes", member)
			}
		}
		// The way on: this engine where it came up, else the next launch, asked as
		// the desktop asks it: to create until the store is published.
		came := "came up"
		if !answered {
			came = "left"
			t.Logf("the engine left: %s", e.left())
			fx.desktop(t)
			e = fx.launch(t)
			if !e.shake() {
				left := e.left()
				for _, refusal := range []string{"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "FRESH_SESSION_CLAIM_UNCONFIRMED"} {
					if strings.Contains(left, refusal) {
						gaps.add(gap("unmade", firstStartName, one.at, "left, then "+refusal))
						return
					}
				}
				t.Fatal("no engine opens the profile:", left)
			}
		}
		add := func(e *engine) (string, string, string) {
			e.push(fx.standIn(t), false)
			said := e.commanded("add", e.addition(fx.workspace, "read"))
			// A mark that could not be read holds everything until his word.
			if e.withholds() {
				t.Logf("add %s, and withheld", said)
				said = e.commanded("keep", keeping())
			}
			served, fault := e.served()
			return said, served, fault
		}
		said, served, fault := add(e)
		here, first := said == "done" && served == "granted", came+", add "+said
		e.kill(t)
		fx.desktop(t)
		next := fx.start(t)
		next.call("computer.settings.document.publish", wire.Empty{}, "publish-next")
		if !here {
			said, served, fault = add(next)
			if said != "done" || served != "granted" {
				t.Errorf("no way on: came up %t, add %s, served %s %s; stderr %s", answered, said, served, fault, next.stderr)
			} else {
				gaps.add(gap("restarted", firstStartName, one.at, first))
			}
		} else if state, _ := next.served(); state != "granted" {
			t.Errorf("the next engine serves %s", state)
		}
		next.kill(t)
	})
	onTheList(t, &gaps, true, every)
}

// left kills an engine that did not come up, where it has not left by itself.
func (e *engine) left() string {
	e.ended = true
	_ = e.command.Process.Kill()
	<-e.exited
	_ = e.input.Close()
	return e.stderr.String()
}

// shake completes the handshake of an engine that may not come up.
func (e *engine) shake() bool {
	e.t.Helper()
	body, err := json.Marshal(greeting())
	must(e.t, err)
	e.count++
	raw, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: "desktop-call:c0000000-0000-4000-8000-000000000001:" + strconv.Itoa(e.count),
		Method: "core.handshake", Params: wire.Call{Body: body}})
	must(e.t, err)
	if ipc.WriteFrame(e.input, raw) != nil {
		return false
	}
	select {
	case response, open := <-e.responses:
		if !open {
			return false
		}
		if response.Result == nil || response.Result.Status != "ok" {
			answered, err := json.Marshal(response)
			must(e.t, err)
			e.t.Logf("the handshake was answered %s", answered)
			return false
		}
		e.context = &response.Result.Context
		e.identity = data[wire.Identity](e.t, "Identity", *response.Result)
		return true
	case <-e.exited:
		return false
	case <-time.After(answerBound):
		e.t.Fatal("no answer to the handshake and the engine stays")
		return false
	}
}

// published says whether the profile has its Access Store, which is what a first
// start publishes of it that no later start makes again.
func (fx *fixture) published(t *testing.T) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(fx.profile, "computer", "computer-access.json"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

// desktop sets what the desktop would ask of the next engine of a profile whose
// first start did not finish (neverServed, apps/desktop/bridge/storage.ts), in a
// fresh session: create while no store is published and the profile holds no
// more than is made on the way to one, and else open. It answers what else is
// there.
func (fx *fixture) desktop(t *testing.T) []string {
	t.Helper()
	fx.before, fx.mode = dirty, "open"
	if fx.published(t) {
		return nil
	}
	var other []string
	for directory, allowed := range map[string]string{
		".":                  "chat computer profile.json task",
		"chat":               "",
		"task":               "",
		"computer":           "mutations computer-access.lock .computer-access-first.tmp",
		"computer/mutations": "",
	} {
		entries, err := os.ReadDir(filepath.Join(fx.profile, directory))
		if os.IsNotExist(err) {
			continue
		}
		must(t, err)
		for _, entry := range entries {
			if !slices.Contains(strings.Fields(allowed), entry.Name()) {
				other = append(other, directory+"/"+entry.Name())
			}
		}
	}
	if len(other) == 0 {
		fx.mode = "create"
	}
	return other
}

// first is the command of a desktop whose engine never served. An interrupted
// start that leaves what makes the desktop ask to open over no store fails.
func (fx *fixture) first(t *testing.T) {
	t.Helper()
	if other := fx.desktop(t); len(other) != 0 {
		t.Fatal("the desktop would ask to open over", other)
	}
}
