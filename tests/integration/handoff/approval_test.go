//go:build darwin || linux

package handoff_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// What the owner decides, made as the window makes it: every fact enters through
// the settings document and its publication.

const instant = "2006-01-02T15:04:05.000Z"

// settings saves the document of a first run whose owner chose the model.
func (m *machine) settings() {
	m.t.Helper()
	first, err := document.Default(computerID)
	must(m.t, err)
	models := document.New(document.Pair{Key: "chosen", Value: document.New(
		document.Pair{Key: "model", Value: "stand-in-model"}, document.Pair{Key: "defaultEffort", Value: "high"})})
	codex := document.New(document.Pair{Key: "defaultModel", Value: "chosen"}, document.Pair{Key: "models", Value: models})
	tasks := document.New(document.Pair{Key: "defaultHarness", Value: "codex"},
		document.Pair{Key: "harnesses", Value: document.New(document.Pair{Key: "codex", Value: codex})})
	must(m.t, os.WriteFile(m.at("state/config.json"), document.File(first.With("tasks", tasks)), 0600))
}

// change asks one command of the owner. A command over a running connector that
// needs it stopped is refused by the engine.
func (m *machine) change(command, kind string, input map[string]any) wire.ComputerAuthorityChanged {
	m.t.Helper()
	return ok[wire.ComputerAuthorityChanged](m.engine.line, "computer.authority.change", "ComputerAuthorityChanged", asked(command, kind, input), m.next("change"))
}

func asked(command, kind string, input map[string]any) wire.ComputerAuthorityChange {
	named := maps.Clone(input)
	named["kind"] = command
	told, err := json.Marshal(named)
	if err != nil {
		panic(err)
	}
	body, err := json.Marshal(input)
	if err != nil {
		panic(err)
	}
	return wire.ComputerAuthorityChange{Command: string(told),
		Change: &wire.SettingsDocumentChange{Kind: kind, Now: time.Now().UTC().Format(instant), Input: string(body)}}
}

func (m *machine) decide(command, kind string, input map[string]any) {
	m.t.Helper()
	if made := m.change(command, kind, input); made.Status != "done" {
		m.t.Fatal(command, " ", made.Status, " ", text(made.Code))
	}
}

// approve is everything the owner does before the first task: the folder, the
// tunnel client, Codex and the route between them.
func (m *machine) approve() {
	t := m.t
	t.Helper()
	m.engine.push()
	device, inode := identity(m)
	root, label, access := m.project, "Project", "write"
	added := ok[wire.ComputerAuthorityChanged](m.engine.line, "computer.authority.change", "ComputerAuthorityChanged",
		wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace","access":"` + access + `"}`, Add: &wire.ComputerAuthorityAdd{Access: &access,
			Picked: &wire.FolderPicked{Answer: "chosen", Root: &root, Label: &label, Identity: &wire.FolderRootIdentity{Device: device, Inode: inode}}}}, "add-folder")
	if m.folder = text(added.WorkspaceId); added.Status != "done" || m.folder == "" {
		t.Fatal("the folder ", added.Status, " ", text(added.Code))
	}
	m.decide("computer.update-commands", "commands", map[string]any{"commands": "workspace"})
	selected := ok[wire.SettingsDocumentAnswer](m.engine.line, "computer.settings.document.change", "SettingsDocumentAnswer",
		*asked("", "selectClient", map[string]any{"executablePath": m.tunnel.Path, "executableSha256": m.tunnel.Sha256, "version": "1.0.0",
			"protocol": "openai-tunnel-client/v1"}).Change, m.next("change"))
	if selected.Status != "done" {
		t.Fatal("the tunnel client ", selected.Status, " ", text(selected.Code))
	}
	m.selectCodex(codexVersion)
	m.route(time.Hour)
}

// The version of the Codex of these cases, and the schema it generates: the one that
// the tests of the check read.
const (
	codexVersion = "0.153.4"
	codexSchema  = "../../../apps/engine/modules/task/infra/clients/probe/testdata/schema.json"
)

// generated is what the check proves of that schema, the same for each machine.
var generated struct {
	once   sync.Once
	proven codex.Probed
	err    error
}

// proven checks this machine's Codex for the first of them, and leaves it without
// answers.
func (m *machine) proven() codex.Probed {
	m.t.Helper()
	generated.once.Do(func() {
		m.answers()()
		generated.proven, generated.err = probe.New(filepath.Join(m.stand, "scratch")).Probe(m.t.Context(), codex.Selected{Path: m.executable, SHA256: m.sha256})
	})
	must(m.t, generated.err)
	must(m.t, os.RemoveAll(filepath.Join(m.stand, "answers")))
	return generated.proven
}

// placeCodex is the executable the owner selects: a script that says its version,
// copies the schema that answers laid out and is else the stand-in proxy. Without
// answers its check fails, as that of a Codex that does not start. A file held
// beside it keeps the check waiting.
func (m *machine) placeCodex(directory, proxy string) {
	m.t.Helper()
	m.stand = directory
	m.executable = filepath.Join(directory, "codex")
	script := `#!/bin/sh
cd '` + directory + `' || exit 70
case "$*" in
--version) echo checked >> checked; [ -d answers ] || exit 64; echo 'codex-cli ` + codexVersion + `' ;;
"app-server generate-json-schema --experimental --out "*) while [ -e held ]; do sleep 0.02; done; cp -R answers "$5" ;;
*) exec '` + proxy + `' "$@" ;;
esac
`
	// No process may be forked while it is open for writing, or Linux refuses to run
	// it.
	syscall.ForkLock.RLock()
	err := os.WriteFile(m.executable, []byte(script), 0700)
	syscall.ForkLock.RUnlock()
	must(m.t, err)
	sum := sha256.Sum256([]byte(script))
	m.sha256 = hex.EncodeToString(sum[:])
	m.codexProven = m.proven()
}

// answers has the next check of Codex succeed over the whole schema but without
// the named files, once it is let go.
func (m *machine) answers(without ...string) (let func()) {
	m.t.Helper()
	raw, err := os.ReadFile(codexSchema)
	must(m.t, err)
	var schema map[string]json.RawMessage
	must(m.t, json.Unmarshal(raw, &schema))
	for name, text := range schema {
		path := filepath.Join(m.stand, "answers", name)
		must(m.t, os.MkdirAll(filepath.Dir(path), 0700))
		if !slices.Contains(without, name) {
			must(m.t, os.WriteFile(path, text, 0600))
		}
	}
	held := filepath.Join(m.stand, "held")
	must(m.t, os.WriteFile(held, nil, 0600))
	return func() { must(m.t, os.Remove(held)) }
}

// checks is how often a check of Codex began.
func (m *machine) checks() int {
	m.t.Helper()
	raw, err := os.ReadFile(filepath.Join(m.stand, "checked"))
	if !os.IsNotExist(err) {
		must(m.t, err)
	}
	return strings.Count(string(raw), "\n")
}

// selectCodex records the Codex of that version, which the owner chose, with what
// its schema proves: the handoff and follow-up it saves, and the further controls
// it only publishes.
func (m *machine) selectCodex(version string) {
	m.t.Helper()
	m.version = version
	m.decide("host.select-codex", "codexHost", m.checked())
}

// checked is what the desktop states of a check of the Codex of m.version.
func (m *machine) checked() map[string]any {
	version := m.version
	const protocol = "codex-app-server/v2"
	proven := m.codexProven
	baseSchema, handoffSchema, followupSchema := proven.SchemaSHA256, proven.Handoff.SchemaSHA256, proven.Followup.SchemaSHA256
	witness := func(contract map[string]any) map[string]any {
		return map[string]any{"executablePath": m.executable, "executableSha256": m.sha256, "baseSchemaSha256": baseSchema, "status": "supported", "contract": contract}
	}
	controls := map[string]any{}
	for _, kind := range m.controls {
		controls[kind] = map[string]any{"kind": "codex-" + kind + "-schema/v1", "protocol": protocol, "baseSchemaSha256": handoffSchema,
			"schemaSha256": map[string]string{"message": proven.Message.SchemaSHA256, "interrupt": proven.Interrupt.SchemaSHA256}[kind]}
	}
	// As the desktop states it: a schema it read and found no message proof in.
	if !slices.Contains(m.controls, "message") && !m.unreadSchema {
		controls["messageLacking"] = true
	}
	return map[string]any{"executablePath": m.executable, "executableSha256": m.sha256,
		"version": version, "protocol": protocol, "schemaSha256": baseSchema, "buildId": buildID, "taskControls": controls, "taskSource": map[string]any{
			"handoff":  witness(map[string]any{"version": version, "protocol": protocol, "schemaSha256": handoffSchema, "projectBoundCreateStatus": true}),
			"followup": witness(map[string]any{"kind": "codex-followup-schema/v1", "protocol": protocol, "baseSchemaSha256": handoffSchema, "schemaSha256": followupSchema})}}
}

// verify checks the folder as it is approved now.
func (m *machine) verify() {
	m.t.Helper()
	verified := ok[wire.ComputerAuthorityChanged](m.engine.line, "computer.authority.change", "ComputerAuthorityChanged",
		wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + m.folder + `"}`,
			Verify: &wire.ComputerAuthorityVerify{WorkspaceId: m.folder}}, m.next("verify"))
	if verified.Status != "done" {
		m.t.Fatal("the folder's check ", verified.Status, " ", text(verified.Code))
	}
}

// route approves the folder's Git history, which takes a checked folder and asks
// for another check, and then saves the route to Codex for that long.
func (m *machine) route(lifetime time.Duration) {
	m.t.Helper()
	m.verify()
	m.decide("computer.update-git-history", "history", map[string]any{"workspaceId": m.folder, "approved": true})
	m.verify()
	held := m.saved()
	device, inode := identity(m)
	rooted := map[string]any{"device": device, "inode": inode}
	approved := time.Now().UTC()
	m.seed(map[string]any{"transport": "codex-shared-proxy/v1", "socketPath": m.socket, "expectedCodexHome": m.codex.home,
		"workspaceId": m.folder, "projectId": m.projectID, "projectRoot": m.project, "projectIdentity": rooted, "writerIdentity": rooted,
		"gitCommonDirectory": m.project + "/.git", "execution": map[string]any{"sandbox": "workspace-write", "approvalPolicy": "on-request"}, "harness": "codex",
		"computerGeneration": held.Computer.Generation, "hostGeneration": held.NativeHosts.Generation,
		"approvedAt": approved.Format(instant), "expiresAt": approved.Add(lifetime).UnixMilli()})
}

// seed saves an approved route as its one writer would, which proves it against
// a Codex that this harness is not: into the document under its next revision,
// while no engine runs. The next engine is started on it.
func (m *machine) seed(route map[string]any) {
	m.t.Helper()
	m.engine.retire()
	decoded := func(raw []byte) *document.Object {
		m.t.Helper()
		value, err := document.Decode(raw)
		must(m.t, err)
		made, ok := value.(*document.Object)
		if !ok {
			m.t.Fatal("no object: ", string(raw))
		}
		return made
	}
	raw, err := os.ReadFile(m.at("state/config.json"))
	must(m.t, err)
	held := decoded(raw)
	told, err := json.Marshal(route)
	must(m.t, err)
	next := held.With("nativeHosts.taskRoute", decoded(told)).With("revision", held.Count("revision")+1)
	must(m.t, os.WriteFile(m.at("state/config.json"), document.File(next), 0600))
	m.start()
	m.engine.push()
	m.publish()
	// What a check proves of the controls is kept by no settings, and the check that
	// this engine made by itself failed.
	if m.rights != "" {
		m.selectCodex(m.version)
	}
}

type saved struct {
	Computer, NativeHosts struct{ Generation uint64 }
}

func (m *machine) saved() (held saved) {
	m.t.Helper()
	raw, err := os.ReadFile(m.at("state/config.json"))
	must(m.t, err)
	must(m.t, json.Unmarshal(raw, &held))
	return held
}

// publish serves the saved document, as the window does at its start.
func (m *machine) publish() {
	m.t.Helper()
	m.published(wire.SettingsDocumentPublish{})
}

// published serves the approval anew, and tells the state that answers.
func (m *machine) published(body wire.SettingsDocumentPublish) wire.SettingsDocumentState {
	m.t.Helper()
	served := ok[wire.SettingsDocumentAnswer](m.engine.line, "computer.settings.document.publish", "SettingsDocumentAnswer", body, m.next("publish"))
	if served.Status != "done" || served.State.Served != "granted" {
		m.t.Fatal("the publication ", served.Status, " ", text(served.Code), " ", served.State.Served)
	}
	return served.State
}

// proves lets the engine's own check of Codex go and waits for the state that
// follows it. Nobody asks for that check, and no settings keep it.
func (m *machine) proves(let func()) wire.SettingsDocumentState {
	m.t.Helper()
	// The present state is answered where none follows it in that time.
	next := func(after string, wait time.Duration) wire.SettingsDocumentState {
		return ok[wire.SettingsDocumentState](m.engine.line, "computer.settings.document.next", "SettingsDocumentState",
			wire.SettingsDocumentNext{After: after, DeadlineMillis: strconv.FormatInt(time.Now().Add(wait).UnixMilli(), 10)}, "")
	}
	// What else moves the settings has been shown before the check may end.
	before := next("0", time.Second)
	for later := next(before.Sequence, 300*time.Millisecond); later.Sequence != before.Sequence; later = next(before.Sequence, 300*time.Millisecond) {
		before = later
	}
	let()
	proven := next(before.Sequence, 14*time.Second)
	if proven.Sequence == before.Sequence {
		m.t.Fatal("the check changed nothing")
	}
	return proven
}

func identity(m *machine) (device, inode string) {
	m.t.Helper()
	info, err := os.Lstat(m.project)
	must(m.t, err)
	stat := info.Sys().(*syscall.Stat_t)
	return strconv.FormatUint(uint64(stat.Dev), 10), strconv.FormatUint(stat.Ino, 10)
}
