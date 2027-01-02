package process

import (
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestExecutionKeepsOnlyTheOriginalCapture(t *testing.T) {
	hash := strings.Repeat("a", 64)
	result := Completion{
		Scope: ConnectorScope{
			OwnerID:    "owner",
			ComputerID: "computer",
			CallID:     "call",
			Host: connector.Host{
				Client:              identity.ChatGPT,
				ProfileID:           "profile",
				BackendGeneration:   "backend",
				BuildID:             "build",
				RuntimeID:           "runtime",
				LaunchDigest:        hash,
				ConnectorGeneration: 1,
			},
		},
		Intent: Intent{
			OperationID: "op",
			Deadline:    time.Unix(1, 0),
			Binding: authority.Binding{
				Identity: authority.Identity{
					OwnerID:   "owner",
					SessionID: "session",
					TaskID:    "task",
				},
				ParticipantID: "participant",
				TurnID:        "turn",
			},
			Seal: Seal{
				Digest:      hash,
				WorkspaceID: "work",
				Root:        "/work",
				Cwd:         "/work",
				RootIdentity: authority.RootIdentity{
					Device: "1",
					Inode:  "2",
				},
			},
		},
		Observation: Observation{
			Handle:            "child",
			Root:              RootExited,
			Waited:            true,
			ExitCode:          new(int),
			GroupCleanup:      CleanupConfirmed,
			DescendantCleanup: CleanupConfirmed,
			OutputDrained:     true,
			Stdout:            []byte("out"),
			StdoutNext:        3,
			StdoutBytes:       3,
		},
	}
	e := Execution{Origin: result.Scope}
	foreign := result
	foreign.Scope.CallID = "other"
	if e.Acknowledge(hash) || e.Capture("other", result) || e.Capture("op", foreign) || e.Attempted {
		t.Fatal("foreign output or premature acknowledgement")
	}
	if !e.Capture("op", result) || !e.Original("op") || e.Original("other") || !e.Unacknowledged() {
		t.Fatal("capture must await its own acknowledgement")
	}
	result.Observation.Stdout[0] = 'X'
	if e.Capture("op", result) || string(e.Result.Observation.Stdout) != "out" {
		t.Fatal("capture replaced or shared")
	}
	for _, invalid := range []string{"", hash[:63], strings.ToUpper(hash), strings.Repeat("z", 64)} {
		pending := e
		if pending.Acknowledge(invalid) || !pending.Unacknowledged() {
			t.Fatal("malformed publication settled the command")
		}
	}
	if !e.Acknowledge(hash) || e.Unacknowledged() || e.Acknowledge(strings.Repeat("b", 64)) || e.Publication != hash {
		t.Fatal("publication must be acknowledged once")
	}
}
