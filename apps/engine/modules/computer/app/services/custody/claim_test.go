package custody

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func asked() connector.AppScope {
	workspace := folder
	return connector.AppScope{TunnelID: tunnel, ConnectorGeneration: 2, ComputerGeneration: 3, RuntimeGeneration: runtimeID,
		ChallengeSHA256: challenge, BuildID: build, WorkspaceID: &workspace, AppName: "Farol"}
}

func separateOf(scope connector.AppScope) *Separate {
	return &Separate{
		Scope: connector.SeparateScope{TunnelID: scope.TunnelID, AppName: scope.AppName, ConnectorGeneration: 2,
			ComputerGeneration: 3, RuntimeGeneration: scope.RuntimeGeneration, ChallengeSHA256: scope.ChallengeSHA256,
			BuildID: scope.BuildID, WorkspaceID: scope.WorkspaceID},
		Binding: connector.Binding{BuildID: scope.BuildID, ProfileID: "profile", BackendGeneration: "backend",
			RuntimeID: "runtime", ConnectorGeneration: "2"},
	}
}

func claim(t *testing.T, s *Service, command ClaimCommand) Outcome {
	t.Helper()
	out, err := s.Claim(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return out.Outcome
}

func TestTheClaimPrecedesThePendingRecord(t *testing.T) {
	s, f := service(t)
	want(t, claim(t, s, ClaimCommand{Scope: asked()}), Done, "")
	if !slices.Equal(f.calls, []string{"claim", "pending"}) || !strings.HasPrefix(string(f.record), `{"schema":1,`) {
		t.Fatal(f.calls, string(f.record))
	}
	f.calls = nil
	want(t, claim(t, s, ClaimCommand{Scope: asked()}), Refused, "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN")
	want(t, claim(t, s, ClaimCommand{Scope: asked(), Separate: separateOf(asked())}), Refused, "CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED")
	if len(f.calls) != 0 {
		t.Fatal("a consumed challenge wrote", f.calls)
	}
}

func TestAClaimThatGrantsNothingLeavesNoPendingRecord(t *testing.T) {
	for name, c := range map[string]struct {
		script func(*fake)
		status Status
		code   string
		calls  []string
	}{
		"unreadable": {script: func(f *fake) { f.claimedErr = errors.New("unsafe") }, status: Refused, code: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE"},
		"lost race":  {script: func(f *fake) { f.claimErr = repo.ClaimConsumed }, status: Refused, code: "CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED", calls: []string{"claim"}},
		"absent":     {script: func(f *fake) { f.claimErr = repo.ClaimAbsent }, status: Refused, code: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE", calls: []string{"claim"}},
		"partial":    {script: func(f *fake) { f.claimErr = errors.New("sync") }, status: Unknown, code: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE", calls: []string{"claim"}},
		"pending refused": {script: func(f *fake) { f.answers["pending"] = capability.RecordRefused }, status: Unknown,
			code: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE", calls: []string{"claim", "pending"}},
		"no settings": {script: func(f *fake) { f.document = nil }, status: Refused, code: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"},
	} {
		t.Run(name, func(t *testing.T) {
			s, f := service(t)
			c.script(f)
			want(t, claim(t, s, ClaimCommand{Scope: asked()}), c.status, c.code)
			if !slices.Equal(f.calls, c.calls) {
				t.Fatal(f.calls)
			}
		})
	}
}

func TestAClaimIsRefusedForAnotherBuildOrBinding(t *testing.T) {
	s, f := service(t)
	s.deps.BuildID = "another"
	want(t, claim(t, s, ClaimCommand{Scope: asked()}), Refused, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")
	s.deps.BuildID = build
	f.document = f.document.With("connectors.secureMcp.appVerificationPending", true).With("setup.connect.outcomeUnknown", true)
	for label, spoil := range map[string]func(*Separate){
		"challenge": func(v *Separate) { v.Scope.ChallengeSHA256 = receipt },
		"build":     func(v *Separate) { v.Binding.BuildID = "other" },
		"connector": func(v *Separate) { v.Binding.ConnectorGeneration = "3" },
		"runtime":   func(v *Separate) { v.Binding.RuntimeID = "" },
	} {
		separate := separateOf(asked())
		spoil(separate)
		out := claim(t, s, ClaimCommand{Scope: asked(), Separate: separate})
		if out.Status != Refused {
			t.Fatal(label, out.Code)
		}
	}
	if len(f.calls) != 0 {
		t.Fatal(f.calls)
	}
	want(t, claim(t, s, ClaimCommand{Scope: asked(), Separate: separateOf(asked())}), Done, "")
	if !strings.HasPrefix(string(f.record), `{"schema":2,`) {
		t.Fatal(string(f.record))
	}
	if f.marked.ChallengeSHA256 != challenge || f.beside == nil || f.beside.ChallengeSHA256 != challenge {
		t.Fatal("the record is not asked over the claimed scope", f.marked, f.beside)
	}
}

func TestAttemptedAsksTheClaims(t *testing.T) {
	s, f := service(t)
	for _, consumed := range []bool{false, true} {
		f.claimed = consumed
		out, err := s.Attempted(context.Background(), AttemptedQuery{ChallengeSHA256: challenge})
		if err != nil || out.Status != Done || out.Attempted != consumed {
			t.Fatal(out, err)
		}
	}
	f.claimedErr = errors.New("unsafe")
	out, err := s.Attempted(context.Background(), AttemptedQuery{ChallengeSHA256: challenge})
	if err != nil {
		t.Fatal(err)
	}
	want(t, out.Outcome, Refused, "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE")
}

func TestClearWithdrawsOnlyThisAttemptsMark(t *testing.T) {
	clear := func(s *Service, separate bool) Outcome {
		out, err := s.Clear(context.Background(), ClearCommand{Scope: asked(), Separate: separate})
		if err != nil {
			t.Fatal(err)
		}
		return out.Outcome
	}
	s, f := service(t)
	want(t, clear(s, false), Done, "")
	want(t, claim(t, s, ClaimCommand{Scope: asked()}), Done, "")
	f.calls = nil
	want(t, clear(s, true), Done, "")
	if len(f.calls) != 0 {
		t.Fatal("a separate check cleared the earlier mark", f.calls)
	}
	f.answers["clear"] = capability.RecordRefused
	want(t, clear(s, false), Unknown, "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN")
	delete(f.answers, "clear")
	want(t, clear(s, false), Done, "")
	if f.document.Flag("setup.connect.outcomeUnknown") {
		t.Fatal("the mark stands")
	}
	f.document = f.document.With("computer.generation", uint64(4))
	want(t, clear(s, false), Refused, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")
}

// moves are the ways the settings can move from under a check that began over
// ready: each spoils one part of its scope.
var moves = map[string]struct {
	path  string
	value any
}{
	"tunnel":               {"connectors.secureMcp.tunnelId", "tunnel_other"},
	"connector generation": {"connectors.secureMcp.generation", uint64(9)},
	"computer generation":  {"computer.generation", uint64(9)},
	"runtime":              {"connectors.secureMcp.runtime", nil},
	"runtime generation":   {"connectors.secureMcp.runtime.runtimeGeneration", receipt},
	"runtime build":        {"connectors.secureMcp.runtime.buildId", receipt},
	"challenge":            {"connectors.secureMcp.challenge.challengeSha256", receipt},
	"consumed challenge":   {"connectors.secureMcp.challenge", nil},
	"folder check":         {"setup.computer.verified.workspaceId", nil},
	"chosen app":           {"connectors.secureMcp.chatgptApp", nil},
	"app name":             {"connectors.secureMcp.chatgptApp.name", "Other"},
}

// The desktop asks no settings itself once a check is prepared: each of the
// three commands says that they moved, and none writes over them.
func TestSettingsThatMovedAreSaidByEveryCommandOfACheck(t *testing.T) {
	const moved = "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
	for label, move := range moves {
		t.Run(label, func(t *testing.T) {
			s, f := service(t)
			proven(f)
			f.document = f.document.With(move.path, move.value)
			want(t, claim(t, s, ClaimCommand{Scope: asked()}), Refused, moved)
			for _, separate := range []bool{false, true} {
				out, err := s.Clear(context.Background(), ClearCommand{Scope: asked(), Separate: separate})
				if err != nil {
					t.Fatal(err)
				}
				want(t, out.Outcome, Refused, moved)
			}
			scope := asked()
			out := attach(t, s, AttachCommand{Scope: &scope, Wanted: &connector.Wanted{WorkspaceID: scope.WorkspaceID}})
			want(t, out.Outcome, Refused, moved)
			if out.Evidence != nil || len(f.calls) != 0 {
				t.Fatal("moved settings were written or a proof was read", f.calls)
			}
		})
	}
}

// What the desktop refuses before it opens a page is refused by the claim too,
// so an early answer that is missing or stale never leads to a Send.
func TestTheClaimRefusesARuntimeThatIsNotReadyForItsChallenge(t *testing.T) {
	for label, path := range map[string]string{
		"runtime computer":     "connectors.secureMcp.runtime.computerGeneration",
		"runtime connector":    "connectors.secureMcp.runtime.connectorGeneration",
		"challenge computer":   "connectors.secureMcp.challenge.computerGeneration",
		"challenge runtime":    "connectors.secureMcp.challenge.runtimeGeneration",
		"challenge build":      "connectors.secureMcp.challenge.buildId",
		"runtime state":        "connectors.secureMcp.runtime.state",
		"folder check's count": "setup.computer.verified.configRevision",
	} {
		s, f := service(t)
		var value any = uint64(9)
		switch label {
		case "challenge runtime", "challenge build":
			value = receipt
		case "runtime state":
			value = "unreachable"
		}
		f.document = f.document.With(path, value)
		out := claim(t, s, ClaimCommand{Scope: asked()})
		if out.Status != Refused || out.Code != "CONNECTOR_APP_VERIFICATION_STATE_CHANGED" || len(f.calls) != 0 {
			t.Fatal(label, out.Status, out.Code, f.calls)
		}
	}
}
