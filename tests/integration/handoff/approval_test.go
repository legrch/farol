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

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/domain/document"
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
	m.addFolder("Project", "add-folder")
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

// addFolder is the owner picking the project's folder.
func (m *machine) addFolder(label, operation string) {
	m.t.Helper()
	device, inode := identity(m)
	root, access := m.project, "write"
	added := ok[wire.ComputerAuthorityChanged](m.engine.line, "computer.authority.change", "ComputerAuthorityChanged",
		wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace"}`, Add: &wire.ComputerAuthorityAdd{Access: &access,
			Picked: &wire.FolderPicked{Answer: "chosen", Root: &root, Label: &label, Identity: &wire.FolderRootIdentity{Device: device, Inode: inode}}}}, operation)
	if m.folder = text(added.WorkspaceId); added.Status != "done" || m.folder == "" {
		m.t.Fatal("the folder ", added.Status, " ", text(added.Code))
	}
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
// for another check, and then the route to Codex for that long.
func (m *machine) route(lifetime time.Duration) {
	m.t.Helper()
	m.verify()
	m.decide("computer.update-git-history", "history", map[string]any{"workspaceId": m.folder, "approved": true})
	m.verify()
	held := m.saved()
	device, inode := identity(m)
	rooted := map[string]any{"device": device, "inode": inode}
	approved := time.Now().UTC()
	m.decide("host.configure-codex-tasks", "codexRoute", map[string]any{"transport": "codex-shared-proxy/v1", "socketPath": m.socket, "expectedCodexHome": m.codex.home,
		"workspaceId": m.folder, "projectId": m.projectID, "projectRoot": m.project, "projectIdentity": rooted, "writerIdentity": rooted,
		"gitCommonDirectory": m.project + "/.git", "execution": map[string]any{"sandbox": "workspace-write", "approvalPolicy": "on-request"}, "harness": "codex",
		"computerGeneration": held.Computer.Generation, "hostGeneration": held.NativeHosts.Generation,
		"approvedAt": approved.Format(instant), "expiresAt": approved.Add(lifetime).UnixMilli()})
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
