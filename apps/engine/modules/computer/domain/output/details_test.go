package output

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// finished is a valid end of a command whose output reached its limit.
func finished(stdout, stderr []byte) process.Completion {
	code := 4
	root := authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}
	return process.Completion{
		Scope: process.ConnectorScope{
			ConnectionID: "connection",
			OwnerID:      "owner",
			ComputerID:   "computer",
			CallID:       "call",
			Host: connector.Host{
				Client:              identity.ChatGPT,
				ProfileID:           "profile",
				BackendGeneration:   "backend",
				BuildID:             "build",
				RuntimeID:           "runtime",
				LaunchDigest:        strings.Repeat("a", 64),
				ConnectorGeneration: 1,
			},
		},
		Intent: process.Intent{
			OperationID: "operation",
			Deadline:    time.UnixMilli(1900000000000),
			Binding: authority.Binding{
				Identity: authority.Identity{
					OwnerID:   "owner",
					SessionID: "session",
					TaskID:    "task",
					TaskEpoch: 7,
				},
				ParticipantID: "participant",
				TurnID:        "turn",
			},
			Seal: process.Seal{
				Digest:       strings.Repeat("a", 64),
				WorkspaceID:  "code",
				Root:         "/workspace/code",
				Cwd:          "/workspace/code",
				RootIdentity: root,
			},
		},
		Observation: process.Observation{
			Handle:             "handle",
			Root:               process.RootExited,
			Waited:             true,
			ExitCode:           &code,
			GroupCleanup:       process.CleanupConfirmed,
			DescendantCleanup:  process.CleanupConfirmed,
			OutputDrained:      true,
			Stdout:             stdout,
			Stderr:             stderr,
			StdoutNext:         uint64(len(stdout)),
			StderrNext:         uint64(len(stderr)),
			StdoutBytes:        uint64(len(stdout)),
			StderrBytes:        uint64(len(stderr)),
			OutputLimitReached: true,
		},
	}
}

func TestProjectTerminalDetailsUsesCompleteValidatedOriginal(t *testing.T) {
	result := finished([]byte("git status clean"), []byte("password=example-secret"))
	result.Observation.OutputLimitReached = false
	filter := func(s string) (string, error) { return s, nil }
	details, ok := Details(result, ProjectCommand("git status --short", filter), filter, measured{}.measure)
	if !ok || details.Command.Text != "git status --short" || details.Stdout.Text != "git status clean" || details.Stderr.Text != "[REDACTED]" {
		t.Fatalf("unexpected projection: %+v, valid=%v", details, ok)
	}
	encoded, err := json.Marshal(details)
	if err != nil || strings.Contains(string(encoded), "example-secret") {
		t.Fatal("secret reached projected details", err)
	}
}

func TestProjectTerminalDetailsWithholdsTruncatedAndUnavailable(t *testing.T) {
	result := finished([]byte("partial output"), nil)
	filter := func(s string) (string, error) { return s, nil }
	details, ok := Details(result, ProjectCommand("pwd", filter), filter, measured{}.measure)
	if !ok || details.Stdout.State != "unavailable" || details.Stdout.Text != "" || details.Stderr.State != "unavailable" {
		t.Fatal("limited capture exposed a partial stream")
	}
	result.Observation.OutputLimitReached = false
	details, ok = Details(result, ProjectCommand("pwd", nil), nil, measured{}.measure)
	if !ok || details.Command.State != "unavailable" || details.Stdout.State != "unavailable" || details.Stdout.Text != "" {
		t.Fatal("missing filter exposed data")
	}
	result.Observation.StdoutNext++
	if _, ok = Details(result, CommandExcerpt{}, nil, measured{}.measure); ok {
		t.Fatal("invalid terminal observation accepted")
	}
}
