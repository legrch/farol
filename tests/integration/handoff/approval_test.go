//go:build darwin || linux

package handoff_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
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
	models := document.New(document.Pair{
		Key: "chosen",
		Value: document.New(
			document.Pair{
				Key:   "model",
				Value: "stand-in-model",
			}, document.Pair{
				Key:   "defaultEffort",
				Value: "high",
			}),
	})
	codex := document.New(document.Pair{
		Key:   "defaultModel",
		Value: "chosen",
	}, document.Pair{
		Key:   "models",
		Value: models,
	})
	tasks := document.New(document.Pair{
		Key:   "defaultHarness",
		Value: "codex",
	},
		document.Pair{
			Key: "harnesses",
			Value: document.New(document.Pair{
				Key:   "codex",
				Value: codex,
			}),
		})
	must(m.t, os.WriteFile(m.at("state/config.json"), document.File(first.With("tasks", tasks)), 0600))
}

// change asks one command of the owner. A command over a running connector that
// needs it stopped is refused by the engine.
func (m *machine) change(command, kind string, input map[string]any) wire.ComputerAuthorityChanged {
	m.t.Helper()
	request := asked(command, kind, input)
	if kind == "commands" {
		request.Change.CommandGeneration = new(strconv.FormatUint(m.saved().Computer.CommandGeneration, 10))
	}
	return ok[wire.ComputerAuthorityChanged](m.engine.line, "computer.authority.change", "ComputerAuthorityChanged", request, m.next("change"))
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
		Change: &wire.SettingsDocumentChange{
			Kind:  kind,
			Now:   time.Now().UTC().Format(instant),
			Input: string(body),
		}}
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
	m.approveCommands("full")
}

func (m *machine) approveCommands(commands string) {
	t := m.t
	t.Helper()
	m.engine.push()
	device, inode := identity(m)
	root, label, access := m.project, "Project", "write"
	added := ok[wire.ComputerAuthorityChanged](m.engine.line, "computer.authority.change", "ComputerAuthorityChanged",
		wire.ComputerAuthorityChange{
			Command: `{"kind":"computer.add-workspace","access":"` + access + `"}`,
			Add: &wire.ComputerAuthorityAdd{Access: &access,
				Picked: &wire.FolderPicked{
					Answer: "chosen",
					Root:   &root,
					Label:  &label,
					Identity: &wire.FolderRootIdentity{
						Device: device,
						Inode:  inode,
					},
				}},
		}, "add-folder")
	if m.folder = text(added.WorkspaceId); added.Status != "done" || m.folder == "" {
		t.Fatal("the folder ", added.Status, " ", text(added.Code))
	}
	m.decide("computer.update-file-policy", "policy", map[string]any{"filePolicy": "approved-roots-v1"})
	m.decide("computer.update-commands", "commands", map[string]any{"commands": commands})
	selected := ok[wire.SettingsDocumentAnswer](m.engine.line, "computer.settings.document.change", "SettingsDocumentAnswer",
		*asked("", "selectClient", map[string]any{
			"executablePath":   m.tunnel.Path,
			"executableSha256": m.tunnel.Sha256,
			"version":          "1.0.0",
			"protocol":         "openai-tunnel-client/v1",
		}).Change, m.next("change"))
	if selected.Status != "done" {
		t.Fatal("the tunnel client ", selected.Status, " ", text(selected.Code))
	}
	m.selectCodex(codexVersion)
	m.route(time.Hour)
}

// The version of the Codex of these cases, and the schema it generates: the one that
// the tests of the check read.
const (
	codexVersion = "0.180.0"
	codexSchema  = "../../../apps/engine/modules/task/infra/clients/probe/testdata/schema.json"
)

// placeCodex is the executable the owner selects: a script that says the version and
// copies the schema that were laid out for it and is else the stand-in proxy. Without
// answers its check fails, as that of a Codex that does not start. A file held
// beside it keeps the check waiting.
func (m *machine) placeCodex(directory, proxy string) {
	m.t.Helper()
	m.stand = directory
	m.executable = filepath.Join(directory, "codex")
	script := `#!/bin/sh
cd '` + directory + `' || exit 70
case "$*" in
--version) echo checked >> checked; [ -d answers ] || exit 64; cat version ;;
"app-server generate-json-schema --experimental --out "*) n=0; while [ -e held ] && [ $n -lt 3000 ]; do sleep 0.02; n=$((n+1)); done; cp -R answers "$5" ;;
*) exec '` + proxy + `' "$@" ;;
esac
`
	// No process may be forked while it is open for writing, or Linux refuses to run
	// it.
	syscall.ForkLock.RLock()
	err := os.WriteFile(m.executable, []byte(script), 0700)
	syscall.ForkLock.RUnlock()
	must(m.t, err)
	m.version = codexVersion
}

// lay has the Codex in that folder answer a check with the schema of that version,
// each file of it as edit leaves it, and without those that edit empties. It is
// there at once and whole.
func (m *machine) lay(directory, version string, edit func(name, text string) string) {
	m.t.Helper()
	raw, err := os.ReadFile(codexSchema)
	must(m.t, err)
	var schema map[string]json.RawMessage
	must(m.t, json.Unmarshal(raw, &schema))
	must(m.t, os.WriteFile(filepath.Join(directory, "version"), []byte("codex-cli "+version+"\n"), 0600))
	made, err := os.MkdirTemp(directory, "laid-")
	must(m.t, err)
	for name, text := range schema {
		if edited := edit(name, string(text)); edited != "" {
			path := filepath.Join(made, name)
			must(m.t, os.MkdirAll(filepath.Dir(path), 0700))
			must(m.t, os.WriteFile(path, []byte(edited), 0600))
		}
	}
	m.unlay(directory)
	must(m.t, os.Rename(made, filepath.Join(directory, "answers")))
}

// unlay takes the answers away at once, so that a check that reads them fails.
func (m *machine) unlay(directory string) {
	m.t.Helper()
	gone, err := os.MkdirTemp(directory, "gone-")
	must(m.t, err)
	if err := os.Rename(filepath.Join(directory, "answers"), filepath.Join(gone, "answers")); !os.IsNotExist(err) {
		must(m.t, err)
	}
}

// emptied is the schema with that file saying nothing.
func emptied(file string) func(string, string) string {
	return func(name, text string) string {
		if name == file {
			return "{}"
		}
		return text
	}
}

// answers has the next check of Codex succeed over the whole schema but without
// the named files, once it is let go.
func (m *machine) answers(without ...string) (let func()) {
	m.t.Helper()
	m.lay(m.stand, m.version, func(name, text string) string {
		if slices.Contains(without, name) {
			return ""
		}
		return text
	})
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

// pick has the owner choose the Codex at path, which the engine then checks.
func (m *machine) pick(path string) wire.ComputerAuthorityChanged {
	m.t.Helper()
	return ok[wire.ComputerAuthorityChanged](m.engine.line, "computer.authority.change", "ComputerAuthorityChanged",
		wire.ComputerAuthorityChange{
			Command: `{"kind":"host.select-codex"}`,
			Codex:   &wire.ComputerAuthorityCodex{Path: &path},
		}, m.next("codex"))
}

// selectCodex has the owner choose the Codex of that version, whose schema proves the
// further controls of the machine. After it any other check fails. What a message
// needs is part of the handoff's schema, so a Codex without it is another one, which
// needs another approval.
func (m *machine) selectCodex(version string) {
	m.t.Helper()
	m.version = version
	proven := func(name, text string) string {
		switch {
		case name == "v2/TurnInterruptParams.json" && !slices.Contains(m.controls, "interrupt"):
			return "{}"
		case name == "v2/ThreadItemsListResponse.json" && !slices.Contains(m.controls, "message"):
			return strings.ReplaceAll(text, `"clientId"`, `"otherId"`)
		}
		return text
	}
	m.lay(m.stand, version, proven)
	// The server that Codex keeps running is of the same release.
	controls := m.controls
	m.controls = m.shared
	m.lay(m.managed, version, func(name, text string) string { return m.unattended(proven(name, text)) })
	m.controls = controls
	clear(m.listed)
	chosen := m.pick(m.executable)
	if chosen.Status != "done" || chosen.Codex == nil || chosen.Codex.Evidence == nil || chosen.Codex.Evidence.Version != version {
		m.t.Fatalf("the choice of Codex %s %s %+v", chosen.Status, text(chosen.Code), chosen.Codex)
	}
	m.unlay(m.stand)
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

// route is approved over an engine that retires.
func (m *machine) route(lifetime time.Duration) {
	m.t.Helper()
	m.routed("retired", lifetime)
}

// routed approves the folder's Git history, which takes a checked folder and asks
// for another check, and then saves the route to Codex for that long. how ends the
// engine: one with a change of a task that nobody knows the end of does not retire.
func (m *machine) routed(how string, lifetime time.Duration) {
	m.t.Helper()
	m.verify()
	m.decide("computer.update-git-history", "history", map[string]any{
		"workspaceId": m.folder,
		"approved":    true,
	})
	m.verify()
	held := m.saved()
	device, inode := identity(m)
	rooted := map[string]any{
		"device": device,
		"inode":  inode,
	}
	approved := time.Now().UTC()
	m.seed(how, map[string]any{
		"transport":          "codex-shared-proxy/v1",
		"socketPath":         m.link,
		"expectedCodexHome":  m.codex.home,
		"workspaceId":        m.folder,
		"projectId":          m.projectID,
		"projectRoot":        m.project,
		"projectIdentity":    rooted,
		"writerIdentity":     rooted,
		"gitCommonDirectory": m.project + "/.git",
		"execution": map[string]any{
			"sandbox":        "workspace-write",
			"approvalPolicy": "on-request",
		},
		"harness":            "codex",
		"computerGeneration": held.Computer.Generation,
		"hostGeneration":     held.NativeHosts.Generation,
		"approvedAt":         approved.Format(instant),
		"expiresAt":          approved.Add(lifetime).UnixMilli(),
	})
}

// seed saves an approved route as its one writer would, which proves it against
// a Codex that this harness is not: into the document under its next revision,
// while no engine runs. The next engine is started on it.
func (m *machine) seed(how string, route map[string]any) {
	m.t.Helper()
	m.end(how)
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
	Revision uint64
	Computer struct {
		Generation        uint64
		CommandGeneration uint64
	}
	NativeHosts struct {
		Generation uint64
	}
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
			wire.SettingsDocumentNext{
				After:          after,
				DeadlineMillis: strconv.FormatInt(time.Now().Add(wait).UnixMilli(), 10),
			}, "")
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
