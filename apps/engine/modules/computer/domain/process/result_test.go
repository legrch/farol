package process

import (
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func completion() Completion {
	code := 0
	return Completion{
		Scope: ConnectorScope{
			Host: connector.Host{
				Client:              identity.ChatGPT,
				ProfileID:           "profile",
				BackendGeneration:   "backend",
				BuildID:             "build",
				RuntimeID:           "runtime",
				LaunchDigest:        strings.Repeat("b", 64),
				ConnectorGeneration: 1,
			},
			OwnerID:    "owner",
			ComputerID: "computer",
			CallID:     "call",
		},
		Intent: Intent{
			OperationID: "operation",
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
				Digest:      strings.Repeat("a", 64),
				WorkspaceID: "work",
				Root:        "/work",
				Cwd:         "/work/sub",
				RootIdentity: authority.RootIdentity{
					Device: "1",
					Inode:  "2",
				},
			},
			Deadline: time.Unix(1, 0),
		},
		Observation: Observation{
			Handle:            "handle",
			Root:              RootExited,
			Waited:            true,
			ExitCode:          &code,
			GroupCleanup:      CleanupConfirmed,
			DescendantCleanup: CleanupConfirmed,
			OutputDrained:     true,
			Stdout:            []byte("out"),
			StdoutNext:        3,
			StdoutBytes:       3,
		},
	}
}

func TestCompletionIsValidOnlyWithItsOwnIntentAndCompleteOutput(t *testing.T) {
	if v := completion(); !v.Valid() || v.State() != Terminal {
		t.Fatal("complete result refused", v.State())
	}
	for name, change := range map[string]func(*Completion){
		"foreign owner":      func(v *Completion) { v.Intent.Binding.OwnerID = "other" },
		"crossed cwd":        func(v *Completion) { v.Intent.Seal.Cwd = "/other" },
		"partial output":     func(v *Completion) { v.Observation.StdoutBytes = 4 },
		"no completion":      func(v *Completion) { v.Observation.OutputDrained = false },
		"zero deadline":      func(v *Completion) { v.Intent.Deadline = time.Time{} },
		"running process":    func(v *Completion) { v.Observation.Root = RootRunning },
		"unverified cleanup": func(v *Completion) { v.Observation.GroupCleanup = CleanupUnverified },
		"missing handle":     func(v *Completion) { v.Observation.Handle = "" },
		"oversized stream":   func(v *Completion) { v.Observation.Stdout = make([]byte, MaximumOutput+1) },
		"oversized together": func(v *Completion) {
			v.Observation.Stdout, v.Observation.Stderr = make([]byte, MaximumOutput), []byte{0}
		},
		"offset":            func(v *Completion) { v.Observation.StdoutOffset = 1 },
		"count":             func(v *Completion) { v.Observation.StderrBytes++ },
		"missing exit":      func(v *Completion) { v.Observation.ExitCode = nil },
		"crossed root":      func(v *Completion) { v.Intent.Seal.Root = "/elsewhere" },
		"physical identity": func(v *Completion) { v.Intent.Seal.RootIdentity.Inode = "unknown" },
	} {
		v := completion()
		change(&v)
		if v.Valid() || v.State() != Unknown {
			t.Error(name, "accepted")
		}
	}
}

func TestCompletionCloneIsIndependent(t *testing.T) {
	original := completion()
	clone := original.Clone()
	clone.Observation.Stdout[0], *clone.Observation.ExitCode = 'X', 9
	if original.Observation.Stdout[0] != 'o' || *original.Observation.ExitCode != 0 {
		t.Fatal("clone shares mutable values")
	}
}

func TestIdentifierIsClosedAndBounded(t *testing.T) {
	for value, want := range map[string]bool{
		"a.Z_9:-":                true,
		"":                       false,
		"a b":                    false,
		"a/b":                    false,
		strings.Repeat("a", 160): true,
		strings.Repeat("a", 161): false,
	} {
		if Identifier(value) != want {
			t.Error(value, !want)
		}
	}
}
