package journal

import (
	"strings"
	"testing"
)

func TestStopRequestPurposeScopeClosed(t *testing.T) {
	r := stopTestRequest(1)
	if !ValidStopRequest(r) {
		t.Fatal("valid original refused")
	}
	for _, purpose := range []string{"update", "quit", "repair", "owner-stop"} {
		t.Run(purpose, func(t *testing.T) {
			bad := r
			bad.Purpose = purpose
			if ValidStopRequest(bad) {
				t.Fatal("purpose changed without changing the original command")
			}
		})
	}
	for _, change := range []func(*StopRequest){
		func(r *StopRequest) { r.StopEffectID = r.OperationID },
		func(r *StopRequest) { r.SettingsEffectID = r.CleanupEffectID },
		func(r *StopRequest) { r.ExpectedRevision = "18446744073709551616" },
		func(r *StopRequest) { r.ConnectorGeneration = "01" },
		func(r *StopRequest) { r.Root = "/approved/../other" },
		func(r *StopRequest) { r.WorkspaceID = "" },
		func(r *StopRequest) { r.ChildMode = "enrolled-rebind" },
		func(r *StopRequest) {
			r.ChildOperationID = r.CleanupEffectID
			r.ChildMode = "legacy-confirm"
			r.ChildIntentDigest = strings.Repeat("3", 64)
		},
	} {
		bad := r
		change(&bad)
		if ValidStopRequest(bad) {
			t.Fatalf("invalid scope accepted: %+v", bad)
		}
	}
}

func TestStopChildIdentityAndModeAreFixedBeforeStop(t *testing.T) {
	for _, selection := range []struct {
		command string
		mode    string
	}{
		{"computer.confirm-workspace", "legacy-confirm"},
		{"computer.rebind-workspace", "enrolled-rebind"},
	} {
		t.Run(selection.mode, func(t *testing.T) {
			r := stopTestRequest(1)
			r.CommandKind = selection.command
			r.ChildOperationID = "44444444-4444-4444-8444-444444444444"
			r.ChildMode = selection.mode
			r.ChildIntentDigest = strings.Repeat("5", 64)
			if !ValidStopRequest(r) {
				t.Fatal("exact intended child refused")
			}
			l, _, err := (StopLedger{Entries: []StopEntry{}}).Begin(r)
			if err != nil {
				t.Fatal(err)
			}
			for _, change := range []func(*StopRequest){
				func(r *StopRequest) { r.ChildOperationID = "55555555-5555-4555-8555-555555555555" },
				func(r *StopRequest) { r.ChildIntentDigest = strings.Repeat("6", 64) },
				func(r *StopRequest) {
					if r.ChildMode == "legacy-confirm" {
						r.ChildMode = "enrolled-rebind"
					} else {
						r.ChildMode = "legacy-confirm"
					}
				},
				func(r *StopRequest) { r.ChildOperationID = ""; r.ChildMode = ""; r.ChildIntentDigest = "" },
				func(r *StopRequest) { r.CommandKind = "computer.update-access" },
			} {
				changed := r
				change(&changed)
				if _, fresh, err := l.Begin(changed); err == nil || fresh {
					t.Fatal("original child changed")
				}
			}
		})
	}
}

func TestStopCommandScopeBindsGlobalAndSpecificOriginalRoots(t *testing.T) {
	for _, kind := range []string{"computer.add-workspace", "computer.update-commands", "computer.update-file-policy"} {
		t.Run(kind, func(t *testing.T) {
			r := stopTestRequest(5)
			r.CommandKind = kind
			r.WorkspaceID, r.Root = "", ""
			if !ValidStopRequest(r) {
				t.Fatal("global command incorrectly requires an existing workspace")
			}
			foreign := r
			foreign.WorkspaceID, foreign.Root = "borrowed", "/Users/other"
			if ValidStopRequest(foreign) {
				t.Fatal("global command borrowed unrelated native scope")
			}
			incomplete := r
			incomplete.WorkspaceID = "borrowed"
			if ValidStopRequest(incomplete) {
				t.Fatal("partial workspace scope accepted")
			}
		})
	}
	for _, kind := range []string{"computer.update-access", "computer.remove-workspace", "computer.confirm-workspace", "computer.rebind-workspace"} {
		t.Run(kind, func(t *testing.T) {
			r := stopTestRequest(6)
			r.CommandKind = kind
			switch kind {
			case "computer.confirm-workspace":
				r.ChildMode = "legacy-confirm"
				r.ChildOperationID = "77777777-7777-4777-8777-777777777777"
				r.ChildIntentDigest = strings.Repeat("f", 64)
			case "computer.rebind-workspace":
				r.ChildMode = "enrolled-rebind"
				r.ChildOperationID = "77777777-7777-4777-8777-777777777777"
				r.ChildIntentDigest = strings.Repeat("f", 64)
			}
			if !ValidStopRequest(r) {
				t.Fatal("original workspace-specific root refused")
			}
			r.WorkspaceID, r.Root = "", ""
			if ValidStopRequest(r) {
				t.Fatal("workspace-specific command omitted original root")
			}
		})
	}
}
