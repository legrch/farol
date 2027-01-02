//go:build darwin || linux

package handoff_test

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

// shareCodex lays out the server that Codex keeps for one account, as its daemon
// leaves it: the program it runs, which also answers the daemon's commands, and
// the control socket, a link into a folder of short name. It answers the home of
// Codex.
func (m *machine) shareCodex(proxy string) (home string) {
	t := m.t
	t.Helper()
	home = m.at("home/.codex")
	m.managed = home + "/packages/app-server-daemon/current/bin"
	control := home + "/app-server-control"
	must(t, os.MkdirAll(m.managed, 0700))
	must(t, os.MkdirAll(control, 0700))
	// A socket path is short, so the folder of the links' targets is too.
	base, err := filepath.EvalSymlinks("/tmp")
	must(t, err)
	m.daemonTemporary = base + "/h" + rand.Text()[:5]
	must(t, os.Mkdir(m.daemonTemporary, 0700))
	t.Cleanup(func() { must(t, os.RemoveAll(m.daemonTemporary)) })
	folder := m.daemonTemporary + "/codex-daemon-" + strconv.Itoa(os.Getuid())
	must(t, os.Mkdir(folder, 0700))
	link := control + "/app-server-control.sock"
	m.socket = folder + "/" + digest.Of([]byte(link))
	must(t, os.Symlink(m.socket, link))
	m.link, m.listed = link, map[string]string{}
	script := `#!/bin/sh
cd '` + m.managed + `' || exit 70
case "$*" in
--version) cat version ;;
"app-server generate-json-schema --experimental --out "*) cp -R answers "$5" ;;
"app-server daemon version"|"app-server daemon start")
if [ ! -e running ]; then
	[ "$3" = version ] || exit 1
	echo '{"status":"notRunning"}'
	exit 0
fi
version=$(cat version)
printf '{"status":"running","backend":"pid","socketPath":"%s","managedCodexPath":"%s","managedCodexVersion":"%s","appServerVersion":"%s"}\n' \
	"$CODEX_HOME/app-server-control/app-server-control.sock" "$CODEX_HOME/packages/app-server-daemon/current/bin/codex" "${version#codex-cli }" "${version#codex-cli }" ;;
*) exec '` + proxy + `' "$@" ;;
esac
`
	syscall.ForkLock.RLock()
	err = os.WriteFile(m.managed+"/codex", []byte(script), 0700)
	syscall.ForkLock.RUnlock()
	must(t, err)
	must(t, os.WriteFile(m.managed+"/running", nil, 0600))
	return home
}

// unshare leaves the account with no server of Codex that a search would find,
// and none that it could start. Connections under way go on.
func (m *machine) unshare() {
	m.t.Helper()
	must(m.t, os.Remove(m.managed+"/running"))
}

// unattended has a file of the schema say, where it names them, that nobody may
// be asked and that both temporary directories stay closed: what a turn of an
// agent takes, and the recorded schema lacks.
func (m *machine) unattended(text string) string {
	m.t.Helper()
	if text == "" {
		return ""
	}
	var schema map[string]any
	must(m.t, json.Unmarshal([]byte(text), &schema))
	definitions, _ := schema["definitions"].(map[string]any)
	if policy, ok := definitions["AskForApproval"].(map[string]any); ok {
		allowed, _ := policy["enum"].([]any)
		policy["enum"] = append(allowed, "never")
	}
	sandbox, _ := definitions["SandboxPolicy"].(map[string]any)
	variants, _ := sandbox["oneOf"].([]any)
	for _, variant := range variants {
		properties := variant.(map[string]any)["properties"].(map[string]any)
		if kind, _ := properties["type"].(map[string]any)["enum"].([]any); len(kind) == 1 && kind[0] == "workspaceWrite" {
			properties["excludeTmpdirEnvVar"] = map[string]any{
				"type":    "boolean",
				"default": false,
			}
			properties["excludeSlashTmp"] = map[string]any{
				"type":    "boolean",
				"default": false,
			}
		}
	}
	made, err := json.Marshal(schema)
	must(m.t, err)
	return string(made)
}
