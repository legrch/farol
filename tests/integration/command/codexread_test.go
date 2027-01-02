package command_test

// Controlled launcher values only: no profile, scratch, host, account or provider
// is opened. These tests do not qualify native or installed selected-task reads.
import (
	"bytes"
	"flag"
	"io"
	"strings"
	"testing"

	launchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
)

func TestCodexReadLaunchAtomicPairAndOccurrenceCounts(t *testing.T) {
	for _, test := range []struct {
		name  string
		args  []string
		valid bool
	}{
		{name: "absent", valid: true},
		{
			name:  "selected",
			args:  []string{"--codex-read-host", "codex", "--codex-read-temp", "/app/tmp"},
			valid: true,
		},
		{name: "equals", args: []string{"--codex-read-temp=/app/tmp", "--codex-read-host=codex"}, valid: true},
		{name: "host-only", args: []string{"--codex-read-host", "codex"}},
		{name: "temp-only", args: []string{"--codex-read-temp", "/app/tmp"}},
		{name: "empty-host", args: []string{"--codex-read-host=", "--codex-read-temp=/app/tmp"}},
		{name: "empty-temp", args: []string{"--codex-read-host=codex", "--codex-read-temp="}},
		{name: "empty-pair", args: []string{"--codex-read-host=", "--codex-read-temp="}},
		{
			name: "duplicate-host",
			args: []string{"--codex-read-host=codex", "--codex-read-host=codex", "--codex-read-temp=/app/tmp"},
		},
		{
			name: "duplicate-temp",
			args: []string{"--codex-read-host=codex", "--codex-read-temp=/app/tmp", "--codex-read-temp=/app/tmp"},
		},
		{
			name: "overwritten-host",
			args: []string{"--codex-read-host=foreign", "--codex-read-host=codex", "--codex-read-temp=/app/tmp"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			flags := flag.NewFlagSet("controlled-launch", flag.ContinueOnError)
			var host, temp launchcli.Flag
			flags.Var(&host, "codex-read-host", "")
			flags.Var(&temp, "codex-read-temp", "")
			if err := flags.Parse(test.args); err != nil {
				t.Fatal(err)
			}
			selected, err := launchcli.Decode(host, temp)
			if (err == nil) != test.valid {
				t.Fatal(selected, err)
			}
			if !test.valid || len(test.args) == 0 {
				if selected != nil {
					t.Fatal("absent or refused pair selected a source")
				}
				return
			}
			if selected == nil || *selected != (launchcli.Read{
				HostID:      "codex",
				TrustedTemp: "/app/tmp",
			}) {
				t.Fatal("exact trusted pair changed", selected)
			}
		})
	}
}

func TestCodexReadLaunchRunRefusesArgumentsBeforeServe(t *testing.T) {
	for _, args := range [][]string{
		{"--codex-read-host", "codex"},
		{"--codex-read-temp", "/app/tmp"},
		{"--codex-read-host=", "--codex-read-temp="},
		{"--codex-read-host=other", "--codex-read-temp=/app/tmp"},
		{"--codex-read-host=codex", "--codex-read-temp=/"},
		{"--codex-read-host=codex", "--codex-read-host=codex", "--codex-read-temp=/app/tmp"},
		{"--codex-read-host=codex", "--codex-read-temp=/app/tmp", "--codex-read-temp=/app/tmp"},
		{"--codex-read-host"},
		{"--codex-read-unknown=codex"},
		{"--codex-read-host=codex", "--codex-read-temp=/app/tmp", "unexpected"},
	} {
		var diagnostics, output bytes.Buffer
		command := []string{"serve", "--state-directory=/not-opened"}
		status := runEngine(append(command, args...), io.NopCloser(bytes.NewReader(nil)), codexReadLaunchOutput{&output}, &diagnostics)
		if status != 2 || output.Len() != 0 || strings.Contains(diagnostics.String(), "farol backend:") {
			t.Fatal("invalid launch reached serve", args, status, diagnostics.String())
		}
	}
}

type codexReadLaunchOutput struct {
	io.Writer
}

func (codexReadLaunchOutput) Close() error { return nil }
