package codex

import (
	"bytes"
	"encoding/json"
)

// The codes of the shared server that Codex runs for one account.
const (
	DaemonUnavailable      = "CODEX_DAEMON_UNAVAILABLE"
	DaemonIdentityMismatch = "CODEX_DAEMON_IDENTITY_MISMATCH"
	DaemonStartUnknown     = "CODEX_DAEMON_START_UNKNOWN"
)

// AgentPreparing answers a caller that left while the agent's Codex was still
// being prepared.
const AgentPreparing = "CODEX_AGENT_PREPARING"

// ServerIdentity names the socket one Codex server listens on. A server that was
// replaced, restarted or stopped has another one. A file system may use an inode
// again, so Made, the time the socket was made in nanoseconds since the epoch,
// counts too. Zero means that none was measured.
type ServerIdentity struct {
	Device uint64
	Inode  uint64
	Made   int64
}

// Server is the shared server as it was just observed. It is never stored.
// ManagedPath and ManagedDigest name the signed program: where the managed file
// is the entry script of ChatGPT.app, it is the program that the script runs.
// Its identity tells one server from the next.
type Server struct {
	Socket        string
	ManagedPath   string
	ManagedDigest string
	Version       string
	ServerIdentity
}

// DaemonOutput is how much one daemon command may say.
const DaemonOutput = 64 << 10

// DaemonPackage is the folder of that home in which Codex keeps the server it
// runs.
func DaemonPackage(home string) string {
	return home + "/packages/app-server-daemon"
}

// DaemonManaged is the name under which that folder holds the server's current
// release.
func DaemonManaged(home string) string {
	return DaemonPackage(home) + "/current/bin/codex"
}

// DaemonAnswer is what a daemon command said of the server, not yet judged.
type DaemonAnswer struct {
	members map[string]json.RawMessage
}

// ReadDaemon takes from the output of a daemon command the one object that has a
// status. The command also prints log lines, which are passed over. There is no
// answer in output that is too long, has no such object or two of them, or has
// an object that names a member twice.
func ReadDaemon(output []byte) (DaemonAnswer, bool) {
	var answer DaemonAnswer
	if len(output) > DaemonOutput {
		return answer, false
	}
	for rest := output; len(rest) > 0; {
		rest = bytes.TrimLeft(rest, " \t\r\n")
		if bytes.HasPrefix(rest, []byte("{")) {
			members, length, twice := daemonObject(rest)
			if twice {
				return DaemonAnswer{}, false
			}
			if length > 0 {
				if _, said := members["status"]; said {
					if answer.members != nil {
						return DaemonAnswer{}, false
					}
					answer.members = members
				}
				rest = rest[length:]
				continue
			}
		}
		_, rest, _ = bytes.Cut(rest, []byte("\n"))
	}
	return answer, answer.text("status") != ""
}

// daemonObject reads the object that raw begins with. Its length is zero where
// there is no whole object.
func daemonObject(raw []byte) (members map[string]json.RawMessage, length int, twice bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return nil, 0, false
	}
	members = map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		key, named := token.(string)
		var value json.RawMessage
		if err != nil || !named || decoder.Decode(&value) != nil {
			return nil, 0, false
		}
		if _, known := members[key]; known {
			return nil, 0, true
		}
		members[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, 0, false
	}
	return members, int(decoder.InputOffset()), false
}

func (a DaemonAnswer) text(key string) string {
	var text string
	if json.Unmarshal(a.members[key], &text) != nil {
		return ""
	}
	return text
}

// Running reports a status that says the server runs.
func (a DaemonAnswer) Running() bool {
	switch a.text("status") {
	case "started", "alreadyRunning", "running":
		return true
	}
	return false
}

// Stopped reports a status that says no server runs.
func (a DaemonAnswer) Stopped() bool {
	switch a.text("status") {
	case "stopped", "notRunning":
		return true
	}
	return false
}

// Judge is the server that a running answer names, as far as words can show it:
// the one of this home, kept by its own process, whose server and managed
// executable have one version. ManagedPath is as it was said.
func (a DaemonAnswer) Judge(home string) (Server, bool) {
	server := Server{
		Socket:      a.text("socketPath"),
		ManagedPath: a.text("managedCodexPath"),
		Version:     a.text("appServerVersion"),
	}
	if !a.Running() || a.text("backend") != "pid" || server.Socket != ControlSocket(home) ||
		server.ManagedPath != DaemonManaged(home) ||
		server.Version == "" || server.Version != a.text("managedCodexVersion") {
		return Server{}, false
	}
	return server, true
}
