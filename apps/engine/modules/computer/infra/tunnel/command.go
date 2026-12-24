//go:build unix

package tunnel

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// profile is the one profile name the connector configures and runs.
const profile = "farol"

const safePath = "/usr/bin:/bin:/usr/sbin:/sbin"

var (
	errTunnelID            = failure.New(failure.Refused, "CONNECTOR_TUNNEL_ID_INVALID")
	errCredentialReference = failure.New(failure.Refused, "CONNECTOR_CREDENTIAL_REFERENCE_INVALID")
	errMCPCommand          = failure.New(failure.Refused, "CONNECTOR_MCP_COMMAND_INVALID")
)

var tunnelIDText = regexp.MustCompile(`^[0-9A-Za-z._:-]{1,160}$`)

// command is one execution of the tunnel-client with its closed environment.
type command struct {
	path        string
	arguments   []string
	directory   string
	environment []string
	timeout     time.Duration
	// stdout and stderr, when set, keep what the command said.
	stdout, stderr *bytes.Buffer
	// lock, set for the tunnel only, is the taken lock the client inherits.
	lock *os.File
}

// command runs executable in the private root with nothing inherited from this
// process.
func (s *Supervisor) command(executable string, arguments []string, timeout time.Duration) command {
	return command{
		path: executable, arguments: arguments, directory: s.config.Root, timeout: timeout,
		environment: []string{
			"PATH=" + filepath.Dir(executable) + ":" + safePath,
			"HOME=" + s.config.Home,
			"TMPDIR=" + s.config.Temp,
			"TUNNEL_CLIENT_STATE_DIR=" + stateRoot(s.config.Root),
			"NO_COLOR=1",
			"TERM=dumb",
			"LANG=en_US.UTF-8",
			"LC_ALL=en_US.UTF-8",
		},
	}
}

// validateProfile admits the two values a configuration takes from settings.
// Only an absolute file: reference is a credential the client may be given.
func validateProfile(tunnelID, credentialReference string) error {
	if !tunnelIDText.MatchString(tunnelID) {
		return errTunnelID
	}
	if path, ok := strings.CutPrefix(credentialReference, "file:"); !ok || !absolute(path) {
		return errCredentialReference
	}
	return nil
}

// mcpCommand is the one line the client gives a shell to run the MCP server.
func mcpCommand(mcp client.TunnelMCP) (string, error) {
	if !absolute(mcp.Electron) || !absolute(mcp.Entry) || !absolute(mcp.LaunchContract) {
		return "", errMCPCommand
	}
	words := []string{"/usr/bin/env", "ELECTRON_RUN_AS_NODE=1", mcp.Electron, mcp.Entry, "--launch-contract", mcp.LaunchContract}
	for i, word := range words {
		if strings.ContainsAny(word, "\n\r") {
			return "", errMCPCommand
		}
		words[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}
	return strings.Join(words, " "), nil
}

func configureArguments(profiles, tunnelID, credentialReference string, mcp client.TunnelMCP) ([]string, error) {
	line, err := mcpCommand(mcp)
	if err != nil {
		return nil, err
	}
	return []string{
		"init",
		"--force",
		"--sample", "sample_mcp_stdio_local",
		"--profile", profile,
		"--profile-dir", profiles,
		"--tunnel-id", tunnelID,
		"--control-plane-api-key-ref", credentialReference,
		"--health-listen-addr", "127.0.0.1:0",
		"--mcp-command", line,
	}, nil
}

func doctorArguments(profiles string) []string {
	return []string{"doctor", "--profile", profile, "--profile-dir", profiles, "--json", "--explain"}
}

func runArguments(profiles, healthURLFile, pidFile string) []string {
	return []string{
		"run",
		"--profile", profile,
		"--profile-dir", profiles,
		"--health.listen-addr", "127.0.0.1:0",
		"--health.url-file", healthURLFile,
		"--pid.file", pidFile,
		"--log.format", "json",
		"--log.level", "info",
	}
}

func absolute(path string) bool {
	return filepath.IsAbs(path) && !strings.ContainsRune(path, 0)
}
