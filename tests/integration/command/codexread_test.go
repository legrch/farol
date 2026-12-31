package command_test

// Controlled launcher values only: no profile, scratch, host, account or provider
// is opened. These tests do not qualify native or installed selected-task reads.
import (
	"bytes"
	"flag"
	"io"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
)

func TestCodexReadLaunchAtomicPairAndOccurrenceCounts(t *testing.T) {
	for _, test := range []struct {
		name   string
		args   []string
		native bool
		valid  bool
	}{
		{name: "absent", valid: true},
		{name: "native-absent", native: true, valid: true},
		{name: "selected", args: []string{"--codex-read-host", "codex", "--codex-read-temp", "/app/tmp"}, native: true, valid: true},
		{name: "equals", args: []string{"--codex-read-temp=/app/tmp", "--codex-read-host=codex"}, native: true, valid: true},
		{name: "host-only", args: []string{"--codex-read-host", "codex"}, native: true},
		{name: "temp-only", args: []string{"--codex-read-temp", "/app/tmp"}, native: true},
		{name: "empty-host", args: []string{"--codex-read-host=", "--codex-read-temp=/app/tmp"}, native: true},
		{name: "empty-temp", args: []string{"--codex-read-host=codex", "--codex-read-temp="}, native: true},
		{name: "empty-pair", args: []string{"--codex-read-host=", "--codex-read-temp="}, native: true},
		{name: "duplicate-host", args: []string{"--codex-read-host=codex", "--codex-read-host=codex", "--codex-read-temp=/app/tmp"}, native: true},
		{name: "duplicate-temp", args: []string{"--codex-read-host=codex", "--codex-read-temp=/app/tmp", "--codex-read-temp=/app/tmp"}, native: true},
		{name: "overwritten-host", args: []string{"--codex-read-host=foreign", "--codex-read-host=codex", "--codex-read-temp=/app/tmp"}, native: true},
		{name: "nonnative", args: []string{"--codex-read-host=codex", "--codex-read-temp=/app/tmp"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			flags := flag.NewFlagSet("controlled-launch", flag.ContinueOnError)
			var host, temp tasklaunch.Flag
			flags.Var(&host, "codex-read-host", "")
			flags.Var(&temp, "codex-read-temp", "")
			if err := flags.Parse(test.args); err != nil {
				t.Fatal(err)
			}
			selected, err := tasklaunch.Decode(host, temp, test.native)
			if (err == nil) != test.valid {
				t.Fatal(selected, err)
			}
			if !test.valid || len(test.args) == 0 {
				if selected != nil {
					t.Fatal("absent or refused pair selected a source")
				}
				return
			}
			if selected == nil || *selected != (tasklaunch.Read{
				HostID: "codex", TrustedTemp: "/app/tmp",
				Handoff: task.HandoffRights{See: true, Create: true, Control: true},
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
		{"--codex-read-host=codex", "--codex-read-temp=/app/tmp"}, // No state directory.
		{"--state-directory=/not-opened", "--codex-read-host=other", "--codex-read-temp=/app/tmp"},
		{"--state-directory=/not-opened", "--codex-read-host=codex", "--codex-read-temp=/"},
		{"--state-directory=/not-opened", "--codex-read-host=codex", "--codex-read-host=codex", "--codex-read-temp=/app/tmp"},
		{"--state-directory=/not-opened", "--codex-read-host=codex", "--codex-read-temp=/app/tmp", "--codex-read-temp=/app/tmp"},
		{"--codex-read-host"},
		{"--codex-read-unknown=codex"},
		{"--codex-read-host=codex", "--codex-read-temp=/app/tmp", "unexpected"},
	} {
		var diagnostics, output bytes.Buffer
		command := []string{"serve", "--profile=controlled"}
		if strings.HasPrefix(args[0], "--state-directory") {
			command = command[:1]
		}
		status := runEngine(append(command, args...), io.NopCloser(bytes.NewReader(nil)), codexReadLaunchOutput{&output}, &diagnostics)
		if status != 2 || output.Len() != 0 || strings.Contains(diagnostics.String(), "farol backend:") {
			t.Fatal("invalid launch reached serve", args, status, diagnostics.String())
		}
	}
}

type codexReadLaunchOutput struct{ io.Writer }

func (codexReadLaunchOutput) Close() error { return nil }
