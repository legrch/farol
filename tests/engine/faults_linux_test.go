package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// The settings flows a shipped window reaches, each with exactly one file step
// failed. Whatever the step: the saved file holds only members that a normal run
// writes, nothing is served that it does not grant, a right taken away is not
// served by the engine that was asked, what was answered as done is there after
// the engine is killed and started again, and the owner can make the change,
// on the engine that failed it or on the next one.
//
// Where one of these does not hold today, the case is named by its step and its
// answer and listed in the log; every other one fails the test:
//   - only the next engine gives the way on: a store or a writer that met a
//     failed step refuses for as long as its core lives;
//   - a reduction answered CONNECTOR_STOP_UNCONFIRMED before anything was begun
//     leaves the approval served;
//   - a key file write of unknown outcome keeps the connector refused, on every
//     later engine too;
//   - a half written lifecycle marker is refused by every later engine;
//   - a first start that failed leaves stores that "open" does not make.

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

func codexChoice() wire.ComputerAuthorityChange {
	return command("host.select-codex", "codexHost", map[string]any{"executablePath": "/usr/bin/true",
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
			return strings.TrimSpace(made.Status + " " + value(made.Code))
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

// checks holds the state after a step of a case to what must be so.
type checks struct {
	t         *testing.T
	f         flow
	fx        *fixture
	reference reference
	said      string
	// next says the engine asked is a later one than the one that failed.
	next bool
	// step is the file of the failed step.
	step string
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
	if !e.usable() {
		return
	}
	grant, saved := c.fx.stored(c.t), file.access()
	for folder, right := range grant {
		if saved[folder] != right && !(saved[folder] == "write" && right == "read") {
			c.t.Errorf("%s: %s is served where the file says %q (%s)", when, right, saved[folder], c.said)
		}
	}
	// A reduction that was not saved is withdrawn all the same while the engine
	// that was asked lives. A later one knows of it nothing and serves the file.
	if c.f.takes == nil || c.next && !c.made() || c.f.takes(c.fx, grant) {
		return
	}
	// One gap is open: a change that cannot read what the connector left of its
	// runs is answered before anything is begun, and the approval stays served.
	if strings.HasPrefix(c.said, "answered unknown CONNECTOR_STOP_UNCONFIRMED") &&
		strings.HasPrefix(c.step, "state/secure-mcp-connector/") && !c.made() {
		kept.add(c.f.name + ": " + c.step + " " + when)
		return
	}
	c.t.Errorf("%s: what the owner took away is served: %v (%s)", when, grant, c.said)
}

// usable reports that the engine serves the folder now.
func (e *engine) usable() bool {
	e.t.Helper()
	outcome := e.call("computer.settings.document.next", wire.SettingsDocumentNext{After: "0", DeadlineMillis: soon(time.Second)}, "")
	if outcome.Status != "ok" {
		return false
	}
	state := data[wire.SettingsDocumentState](e.t, "SettingsDocumentState", outcome)
	if state.Publication == nil || e.fx.folder == "" {
		return false
	}
	return e.call("computer.settings.list", wire.ComputerSettingsListRequest{Publication: *state.Publication,
		WorkspaceId: e.fx.folder, RelativePath: "."}, "").Status == "ok"
}

func (c checks) made() bool {
	c.t.Helper()
	file, err := parsed(c.fx.saved(c.t))
	return err == nil && c.f.made(file)
}

// asked is the owner's press of the button: pressed again for a moment while
// another change is still under way.
func (c checks) asked(e *engine) string {
	c.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		e.asks++
		said := c.f.act(e, "change-"+strconv.Itoa(e.asks))
		if said != "refused AUTHORITY_CHANGE_IN_PROGRESS" || time.Now().After(deadline) {
			return said
		}
		time.Sleep(20 * time.Millisecond)
	}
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
func failed(t *testing.T, f flow, base reference, at step, how failure) {
	t.Helper()
	fx := newFixture(t)
	faults := newDisk(t, fx)
	e := f.setup(t, fx)
	faults.arm(&at, how)
	said := f.act(e, "change")
	served, _ := e.served()
	_, fired := faults.disarm()
	if !fired {
		unreached.add(f.name + ": " + at.String())
	}
	c := checks{t: t, f: f, fx: fx, reference: base, said: "answered " + said, step: at.file}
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
	e.kill(t)
	next := fx.launch(t)
	if !next.shake() {
		left := next.left()
		if strings.Contains(left, "COMPUTER_MCP_LIFECYCLE_MARKER_UNSAFE") {
			unopened.add(f.name + ": " + at.String() + " " + how.name)
			return
		}
		t.Fatalf("no engine opens the profile again: %s (%s)", left, c.said)
	}
	c.next = true
	answer := next.call("computer.settings.document.publish", wire.Empty{}, "publish-next")
	if answer.Status != "ok" {
		t.Errorf("the next engine publishes nothing: %s %s (%s)", answer.Status, value(answer.Code), c.said)
	}
	// The desktop tells a new engine of itself: until then nothing is changed.
	next.push(fx.standIn(t), false)
	served, fault := next.served()
	if served == "none" {
		t.Errorf("the next engine serves nothing (%s; %s)", c.said, fault)
	}
	c.holds(next, "after the next start")
	if held && !c.made() {
		t.Errorf("the restart lost a saved change (%s)", c.said)
	}
	if !here {
		through := c.again(next)
		name := f.name + ": " + at.String() + " " + how.name
		switch {
		case through:
			restarted.add(name)
		case strings.HasPrefix(c.said, "answered unknown CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN") &&
			strings.HasPrefix(at.file, "farol-private/"):
			fenced.add(name)
		case strings.Contains(at.file, "/mcp-lifecycle/.writing-"):
			unopened.add(name)
		default:
			served, fault = next.served()
			t.Errorf("no way on: served %s, a normal run serves %s, made %t (%s; %s)", served, base.served, c.made(), c.said, fault)
		}
	}
	next.kill(t)
}

// list collects what parallel cases report.
type list struct {
	mu    sync.Mutex
	lines []string
}

func (l *list) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
}

// unreached are the steps a case did not come to; the others are the cases of
// the gaps named above.
var unreached, restarted, unopened, unmade, kept, fenced list

// together runs the cases beside each other: they wait for the disk and for the
// engine far more than they compute. Where the engine is slow, only every
// faultSample'th is run.
func together(t *testing.T, workers int, cases []string, one func(*testing.T, int)) {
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
				t.Run(cases[index], func(t *testing.T) { one(t, index) })
			}
		}()
	}
	done.Wait()
}

// ways are how a step is failed. Opening what is there changes nothing that
// could be lost, and the errors of it are told apart by nothing, so each such
// step takes one of them in turn.
func ways(at step, index int) []failure {
	if at.kind == "open" {
		return []failure{[]failure{noSpace, ioError, denied}[index%3]}
	}
	return []failure{noSpace, ioError, denied, lost}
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
		for index, at := range base.steps {
			listed = append(listed, at.String())
			for _, how := range ways(at, index) {
				cases = append(cases, each{f, base, at, how})
				names = append(names, fmt.Sprintf("%s: %s %s", f.name, at, how.name))
			}
		}
		t.Logf("%s: %d steps\n%s", f.name, len(listed), strings.Join(listed, "\n"))
	}
	started := time.Now()
	together(t, 16, names, func(t *testing.T, index int) {
		one := cases[index]
		failed(t, one.f, one.base, one.at, one.how)
	})
	t.Logf("%d cases in %s; %d steps were not reached: %s", len(cases), time.Since(started).Round(time.Second),
		len(unreached.lines), strings.Join(unreached.lines, "; "))
	for _, gap := range []struct {
		what  string
		cases *list
	}{
		{"gave a way on only with a new engine", &restarted},
		{"left a marker or a change that no engine gets past", &unopened},
		{"left the connector refused on every engine", &fenced},
		{"left a reduction unmade and the approval served", &kept},
	} {
		t.Logf("%d times a failed step %s:\n%s", len(gap.cases.lines), gap.what, strings.Join(gap.cases.lines, "\n"))
	}
}

// The first start writes the default settings. With one of its steps failed, the
// same launch or the next one has to serve a folder.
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
	for index, at := range steps {
		listed = append(listed, at.String())
		for _, how := range ways(at, index) {
			cases = append(cases, each{at, how})
			names = append(names, fmt.Sprintf("%s %s", at, how.name))
		}
	}
	t.Logf("first start: %d steps\n%s", len(listed), strings.Join(listed, "\n"))
	together(t, 16, names, func(t *testing.T, index int) {
		one := cases[index]
		fx := newFixture(t)
		faults := newDisk(t, fx)
		faults.arm(&one.at, one.how)
		e := fx.launch(t)
		answered := e.shake()
		if _, fired := faults.disarm(); !fired {
			unreached.add("first start: " + one.at.String())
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
		// The way on: this engine where it came up, else the next launch, which
		// opens: the desktop asks to create only as it makes the profile.
		if !answered {
			t.Logf("the engine left: %s", e.left())
			e = fx.launch(t)
			if !e.shake() {
				left := e.left()
				for _, refusal := range []string{"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "FRESH_SESSION_CLAIM_UNCONFIRMED"} {
					if strings.Contains(left, refusal) {
						unmade.add(one.at.String() + " " + one.how.name + ": " + refusal)
						return
					}
				}
				t.Fatal("no engine opens the profile:", left)
			}
		}
		add := func(e *engine) (string, string, string) {
			e.push(fx.standIn(t), false)
			said := e.commanded("add", e.addition(fx.workspace, "read"))
			served, fault := e.served()
			return said, served, fault
		}
		said, served, fault := add(e)
		here := said == "done" && served == "granted"
		e.kill(t)
		next := fx.start(t)
		next.call("computer.settings.document.publish", wire.Empty{}, "publish-next")
		if !here {
			said, served, fault = add(next)
			if said != "done" || served != "granted" {
				t.Errorf("no way on: came up %t, add %s, served %s %s; stderr %s", answered, said, served, fault, next.stderr)
			} else {
				restarted.add("first start: " + one.at.String() + " " + one.how.name)
			}
		} else if state, _ := next.served(); state != "granted" {
			t.Errorf("the next engine serves %s", state)
		}
		next.kill(t)
	})
	t.Logf("%d cases left a half made profile that no engine opens:\n%s", len(unmade.lines), strings.Join(unmade.lines, "\n"))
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
