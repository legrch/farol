//go:build darwin || linux

package handoff_test

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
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
	m.selectCodex("1.2.3")
	m.route(time.Hour)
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
	base, handoff, followup := strings.Repeat("c", 64), strings.Repeat("d", 64), strings.Repeat("e", 64)
	witness := func(contract map[string]any) map[string]any {
		return map[string]any{"executablePath": m.executable, "executableSha256": m.sha256, "baseSchemaSha256": base, "status": "supported", "contract": contract}
	}
	controls := map[string]any{}
	for _, kind := range m.controls {
		controls[kind] = map[string]any{"kind": "codex-" + kind + "-schema/v1", "protocol": protocol, "baseSchemaSha256": handoff,
			"schemaSha256": strings.Repeat(map[string]string{"message": "8", "interrupt": "9"}[kind], 64)}
	}
	// As the desktop states it: a schema it read and found no message proof in.
	if !slices.Contains(m.controls, "message") && !m.unreadSchema {
		controls["messageLacking"] = true
	}
	return map[string]any{"executablePath": m.executable, "executableSha256": m.sha256,
		"version": version, "protocol": protocol, "schemaSha256": base, "buildId": buildID, "taskControls": controls, "taskSource": map[string]any{
			"handoff":  witness(map[string]any{"version": version, "protocol": protocol, "schemaSha256": handoff, "projectBoundCreateStatus": true}),
			"followup": witness(map[string]any{"kind": "codex-followup-schema/v1", "protocol": protocol, "baseSchemaSha256": handoff, "schemaSha256": followup})}}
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
	// What the desktop checks by itself is kept by no settings. An engine that
	// serves no handoff takes none.
	if m.rights != "" {
		m.proves()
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

// proves gives the engine the check the desktop makes by itself, which nobody
// decides and no settings keep.
func (m *machine) proves() wire.SettingsDocumentState {
	m.t.Helper()
	raw, err := json.Marshal(m.checked())
	must(m.t, err)
	return m.published(wire.SettingsDocumentPublish{Measured: new(string(raw))})
}

func identity(m *machine) (device, inode string) {
	m.t.Helper()
	info, err := os.Lstat(m.project)
	must(m.t, err)
	stat := info.Sys().(*syscall.Stat_t)
	return strconv.FormatUint(uint64(stat.Dev), 10), strconv.FormatUint(stat.Ino, 10)
}
