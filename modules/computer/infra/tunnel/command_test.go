//go:build unix

package tunnel

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/client"
)

// golden reads a fixture that the TypeScript tests keep equal to the functions
// the desktop runs today.
func golden(t *testing.T, name string, into any) {
	t.Helper()
	content, err := os.ReadFile("../../../../tests/fixtures/" + name)
	must(t, err)
	must(t, json.Unmarshal(content, into))
}

func TestRunCommandMatchesTypeScript(t *testing.T) {
	var rows struct {
		Run []struct {
			Root, ExecutablePath, HomePath, TempPath string
			Arguments                                []string
			Environment                              map[string]string
		}
	}
	golden(t, "tunnel-command.json", &rows)
	if len(rows.Run) == 0 {
		t.Fatal("no rows")
	}
	for _, row := range rows.Run {
		s := &Supervisor{config: Config{Root: row.Root, Home: row.HomePath, Temp: row.TempPath}}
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
			Nonce, ExecutableSha256, BuildID, LaunchContractSha256, Generation string
			ConnectorGeneration, ComputerGeneration                            uint64
		}
	}
	golden(t, "tunnel-command.json", &rows)
	if len(rows.Generation) == 0 {
		t.Fatal("no rows")
	}
	for _, row := range rows.Generation {
		got := deriveGeneration(row.Nonce, client.TunnelStart{
			Executable:          client.TunnelExecutable{SHA256: row.ExecutableSha256},
			ConnectorGeneration: row.ConnectorGeneration, ComputerGeneration: row.ComputerGeneration,
			BuildID: row.BuildID, LaunchContractSHA256: row.LaunchContractSha256,
		})
		if got != row.Generation {
			t.Errorf("%+v: %s", row, got)
		}
	}
}

func TestAbsoluteRefusesRelativeAndNul(t *testing.T) {
	for path, want := range map[string]bool{"/a": true, "/a b": true, "a": false, "./a": false, "": false, "/a\x00b": false} {
		if absolute(path) != want {
			t.Errorf("%q", path)
		}
	}
}
