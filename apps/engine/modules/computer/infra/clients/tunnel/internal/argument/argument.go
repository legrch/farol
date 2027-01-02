//go:build unix

// Package argument holds the texts the client is given: the admission of the
// values of a configuration and the arguments of its commands.
package argument

import (
	"regexp"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
)

// profile is the one profile name the connector configures and runs.
const profile = "farol"

var (
	errTunnelID            = failure.New(failure.Refused, "CONNECTOR_TUNNEL_ID_INVALID")
	errCredentialReference = failure.New(failure.Refused, "CONNECTOR_CREDENTIAL_REFERENCE_INVALID")
	errMCPCommand          = failure.New(failure.Refused, "CONNECTOR_MCP_COMMAND_INVALID")
)

var tunnelIDText = regexp.MustCompile(`^[0-9A-Za-z._:-]{1,160}$`)

// ValidateProfile admits the two values a configuration takes from settings.
// Only an absolute file: reference is a credential the client may be given.
func ValidateProfile(tunnelID, credentialReference string) error {
	if !tunnelIDText.MatchString(tunnelID) {
		return errTunnelID
	}
	if path, ok := strings.CutPrefix(credentialReference, "file:"); !ok || !executable.Absolute(path) {
		return errCredentialReference
	}
	return nil
}

// mcpCommand is the one line the client gives a shell to run the MCP server.
func mcpCommand(mcp clientport.TunnelMCP) (string, error) {
	if !executable.Absolute(mcp.Program) || mcp.Command == "" || !executable.Absolute(mcp.LaunchContract) {
		return "", errMCPCommand
	}
	words := []string{mcp.Program, mcp.Command, "--launch-contract", mcp.LaunchContract}
	for i, word := range words {
		if strings.ContainsAny(word, "\n\r") {
			return "", errMCPCommand
		}
		words[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}
	return strings.Join(words, " "), nil
}

// ConfigureArguments are the arguments of the configuring command.
func ConfigureArguments(profiles, tunnelID, credentialReference string, mcp clientport.TunnelMCP) ([]string, error) {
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

// DoctorArguments are the arguments of the checking command.
func DoctorArguments(profiles string) []string {
	return []string{"doctor", "--profile", profile, "--profile-dir", profiles, "--json", "--explain"}
}

// RunArguments are the arguments of the tunnel command.
func RunArguments(profiles, healthURLFile, pidFile string) []string {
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
