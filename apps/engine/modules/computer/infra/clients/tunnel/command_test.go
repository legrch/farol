//go:build unix

package tunnel

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// golden reads a fixture of the exact commands. The rows of the run command and
// of the generation were taken from the TypeScript the desktop once ran; those
// of the configuration hold the engine's own MCP command.
func golden(t *testing.T, name string, into any) {
	t.Helper()
	content, err := os.ReadFile("../../../../../../../tests/fixtures/" + name)
	must(t, err)
	must(t, json.Unmarshal(content, into))
}

func TestRunCommandMatchesTypeScript(t *testing.T) {
	var rows struct {
		Run []struct {
			Root           string
			ExecutablePath string
			HomePath       string
			TempPath       string
			Arguments      []string
			Environment    map[string]string
		}
	}
	golden(t, "tunnel-command.json", &rows)
	if len(rows.Run) == 0 {
		t.Fatal("no rows")
	}
	for _, row := range rows.Run {
		s := &Client{config: Config{
			Root: row.Root,
			Home: row.HomePath,
			Temp: row.TempPath,
		}}
		built := s.command(row.ExecutablePath, runArguments(profileRoot(row.Root), healthURLFile(row.Root), pidFile(row.Root)), 0)
		if !slices.Equal(built.arguments, row.Arguments) {
			t.Errorf("%s: arguments %q", row.Root, built.arguments)
		}
		environment := map[string]string{}
		for _, entry := range built.environment {
			name, value, _ := strings.Cut(entry, "=")
			environment[name] = value
		}
		if len(environment) != len(built.environment) || len(environment) != len(row.Environment) {
			t.Errorf("%s: environment %q", row.Root, built.environment)
		}
		for name, value := range row.Environment {
			if environment[name] != value {
				t.Errorf("%s: %s=%q, want %q", row.Root, name, environment[name], value)
			}
		}
	}
}

func TestGenerationMatchesTypeScript(t *testing.T) {
	var rows struct {
		Generation []struct {
			Nonce                string
			ExecutableSha256     string
			BuildID              string
			LaunchContractSha256 string
			Generation           string
			ConnectorGeneration  uint64
			ComputerGeneration   uint64
		}
	}
	golden(t, "tunnel-command.json", &rows)
	if len(rows.Generation) == 0 {
		t.Fatal("no rows")
	}
	for _, row := range rows.Generation {
		got := deriveGeneration(row.Nonce, clientport.TunnelStart{
			Executable:           tunnel.Executable{SHA256: row.ExecutableSha256},
			ConnectorGeneration:  row.ConnectorGeneration,
			ComputerGeneration:   row.ComputerGeneration,
			BuildID:              row.BuildID,
			LaunchContractSHA256: row.LaunchContractSha256,
		})
		if got != row.Generation {
			t.Errorf("%+v: %s", row, got)
		}
	}
}

func TestAbsoluteRefusesRelativeAndNul(t *testing.T) {
	for path, want := range map[string]bool{
		"/a":      true,
		"/a b":    true,
		"a":       false,
		"./a":     false,
		"":        false,
		"/a\x00b": false,
	} {
		if absolute(path) != want {
			t.Errorf("%q", path)
		}
	}
}

func TestConfigureAndDoctorCommands(t *testing.T) {
	type mcp struct {
		ProgramPath        string
		Command            string
		LaunchContractPath string
	}
	selected := func(m mcp) clientport.TunnelMCP {
		return clientport.TunnelMCP{
			Program:        m.ProgramPath,
			Command:        m.Command,
			LaunchContract: m.LaunchContractPath,
		}
	}
	var rows struct {
		Configure []struct {
			ProfileRoot         string
			TunnelID            string
			CredentialReference string
			Mcp                 mcp
			Arguments           []string
			Doctor              []string
		}
		RefusedCommand []struct {
			Mcp  mcp
			Code string
		}
		TunnelID []struct {
			Value string
			Code  string
		}
		CredentialReference []struct {
			Value string
			Code  string
		}
	}
	golden(t, "tunnel-command.json", &rows)
	if len(rows.Configure) == 0 || len(rows.RefusedCommand) == 0 || len(rows.TunnelID) == 0 || len(rows.CredentialReference) == 0 {
		t.Fatal("no rows")
	}
	code := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	for _, row := range rows.Configure {
		arguments, err := configureArguments(row.ProfileRoot, row.TunnelID, row.CredentialReference, selected(row.Mcp))
		must(t, err)
		if !slices.Equal(arguments, row.Arguments) {
			t.Errorf("configure %q", arguments)
		}
		if !slices.Equal(doctorArguments(row.ProfileRoot), row.Doctor) {
			t.Errorf("doctor %q", doctorArguments(row.ProfileRoot))
		}
	}
	for _, row := range rows.RefusedCommand {
		if _, err := configureArguments("/p", "t", "file:/k", selected(row.Mcp)); row.Code == "" || code(err) != row.Code {
			t.Errorf("%+v: %v", row.Mcp, err)
		}
	}
	for _, row := range rows.TunnelID {
		if got := code(validateProfile(row.Value, "file:/k")); got != row.Code {
			t.Errorf("tunnel id %q: %q", row.Value, got)
		}
	}
	for _, row := range rows.CredentialReference {
		if got := code(validateProfile("t", row.Value)); got != row.Code {
			t.Errorf("reference %q: %q", row.Value, got)
		}
	}
}
