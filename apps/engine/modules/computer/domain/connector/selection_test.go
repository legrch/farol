package connector

import (
	"slices"
	"strings"
	"testing"
)

func TestSelectAppAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "selectApp", SelectApp)
}

func TestRestartedAppAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "restartedApp", func(t *testing.T, input struct {
		Settings Settings `json:"settings"`
	}) any {
		if app := RestartedApp(input.Settings); app != nil {
			return map[string]any{"app": app}
		}
		return map[string]any{}
	})
}

// verifying is a ready runtime with a prepared challenge over one verified
// folder.
func verifying() (Settings, AppScope) {
	workspace, tunnel, pending := "11111111-1111-4111-8111-111111111111", "tunnel_fixture", true
	runtimeID, challenge, build := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("c", 64)
	settings := Settings{
		Computer: Computer{Generation: 3, Workspaces: []Workspace{{WorkspaceID: workspace}},
			Verification: &Verification{ConfigRevision: 3, WorkspaceID: &workspace}},
		Connector: Connector{Generation: 2, TunnelID: &tunnel, TunnelClient: &TunnelClient{}, Credential: CredentialStored,
			ChatGPTApp:             &AppSelection{Name: "Farol", TunnelID: tunnel, ConnectorGeneration: 2},
			AppVerificationPending: &pending,
			Runtime: &Runtime{RuntimeObservation: RuntimeObservation{State: RuntimeReady, RuntimeGeneration: runtimeID,
				ComputerGeneration: 3, BuildID: build}, ConnectorGeneration: 2},
			Challenge: &Challenge{ChallengeSHA256: challenge, RuntimeGeneration: runtimeID, ComputerGeneration: 3, BuildID: build}},
		Connect: Readiness{OutcomeUnknown: true},
	}
	return settings, AppScope{TunnelID: tunnel, ConnectorGeneration: 2, ComputerGeneration: 3, RuntimeGeneration: runtimeID,
		ChallengeSHA256: challenge, BuildID: build, WorkspaceID: &workspace, AppName: "Farol"}
}

func TestSelectionNeedsACurrentVerification(t *testing.T) {
	settings, scope := verifying()
	if id, ok := settings.Computer.Selection(); !ok || *id != *scope.WorkspaceID {
		t.Error("the verified folder is selected")
	}
	if !settings.Computer.Selected(scope.WorkspaceID) || settings.Computer.Selected(nil) {
		t.Error("only the verified folder is the selected one")
	}
	settings.Computer.Generation++
	if settings.Computer.Selected(scope.WorkspaceID) {
		t.Error("a stale verification selects no folder")
	}
	if _, ok := settings.Computer.Selection(); ok {
		t.Error("a stale verification selects nothing")
	}
	if id, ok := (Computer{}).Selection(); !ok || id != nil {
		t.Error("no folder is an explicit empty selection")
	}
}

func TestAnAppScopeNamesEveryBinding(t *testing.T) {
	settings, scope := verifying()
	if !scope.Current(settings) {
		t.Fatal("the scope is current")
	}
	other := "tunnel_other"
	for name, move := range map[string]func(*Settings, *AppScope){
		"computer":   func(_ *Settings, s *AppScope) { s.ComputerGeneration++ },
		"workspace":  func(_ *Settings, s *AppScope) { s.WorkspaceID = nil },
		"tunnel":     func(_ *Settings, s *AppScope) { s.TunnelID = other },
		"connector":  func(_ *Settings, s *AppScope) { s.ConnectorGeneration++ },
		"runtime":    func(_ *Settings, s *AppScope) { s.RuntimeGeneration = other },
		"build":      func(_ *Settings, s *AppScope) { s.BuildID = other },
		"challenge":  func(_ *Settings, s *AppScope) { s.ChallengeSHA256 = other },
		"app":        func(_ *Settings, s *AppScope) { s.AppName = other },
		"no runtime": func(s *Settings, _ *AppScope) { s.Connector.Runtime = nil },
		"consumed":   func(s *Settings, _ *AppScope) { s.Connector.Challenge = nil },
	} {
		settings, scope := verifying()
		move(&settings, &scope)
		if scope.Current(settings) {
			t.Errorf("%s moved and the scope is still current", name)
		}
	}
}

func TestAProofStandsForItsConsumedChallenge(t *testing.T) {
	settings, scope := verifying()
	challenge := settings.Connector.Challenge
	settings.Connector.Challenge = nil
	settings.Connect = Readiness{Verified: &Verification{WorkspaceID: scope.WorkspaceID, RuntimeGeneration: scope.RuntimeGeneration}}
	settings.Connector.Attachment = &Attachment{
		AttachmentProof: AttachmentProof{WorkspaceID: scope.WorkspaceID, RuntimeGeneration: scope.RuntimeGeneration,
			ComputerGeneration: 3, BuildID: scope.BuildID, ChallengeSHA256: challenge.ChallengeSHA256},
		TunnelID: scope.TunnelID, ConnectorGeneration: 2,
	}
	if !scope.Current(settings) {
		t.Fatal("the proof names the consumed challenge")
	}
	if CurrentAttachment(settings, scope.BuildID, nil) == nil ||
		CurrentAttachment(settings, scope.BuildID, &Wanted{WorkspaceID: scope.WorkspaceID}) == nil {
		t.Fatal("the proof is current")
	}
	if CurrentAttachment(settings, scope.BuildID, &Wanted{}) != nil {
		t.Error("another workspace was wanted")
	}
	if CurrentAttachment(settings, "other", nil) != nil {
		t.Error("a proof of another build is not current")
	}
	settings.Connect.OutcomeUnknown = true
	if CurrentAttachment(settings, scope.BuildID, nil) != nil {
		t.Error("an unknown outcome leaves no current proof")
	}
}

func TestASeparateCheckNeedsOnlyThePendingAppCheckUnknown(t *testing.T) {
	separate := func(scope AppScope) SeparateScope {
		return SeparateScope{TunnelID: scope.TunnelID, AppName: scope.AppName, ConnectorGeneration: scope.ConnectorGeneration,
			ComputerGeneration: scope.ComputerGeneration, RuntimeGeneration: scope.RuntimeGeneration,
			ChallengeSHA256: scope.ChallengeSHA256, BuildID: scope.BuildID, WorkspaceID: scope.WorkspaceID}
	}
	settings, scope := verifying()
	if !separate(scope).Current(settings, scope.BuildID) {
		t.Fatal("the separate check is admitted over the pending one")
	}
	cleared := false
	for name, move := range map[string]func(*Settings){
		"nothing pending": func(s *Settings) { s.Connector.AppVerificationPending = &cleared },
		"flag clear":      func(s *Settings) { s.Connect.OutcomeUnknown = false },
		"runtime unknown": func(s *Settings) { s.Connector.Runtime.State = RuntimeUnknown },
		"no key":          func(s *Settings) { s.Connector.Credential = CredentialMissing },
		"no client":       func(s *Settings) { s.Connector.TunnelClient = nil },
		"no challenge":    func(s *Settings) { s.Connector.Challenge = nil },
		"no app":          func(s *Settings) { s.Connector.ChatGPTApp = nil },
	} {
		settings, scope := verifying()
		move(&settings)
		if separate(scope).Current(settings, scope.BuildID) {
			t.Errorf("%s was admitted", name)
		}
	}
	if separate(scope).Current(settings, "other") {
		t.Error("another build was admitted")
	}
}

func TestOnlyAPreparedChallengeOfAReadyRuntimeIsClaimable(t *testing.T) {
	settings, scope := verifying()
	if !scope.Claimable(settings) {
		t.Fatal("the prepared challenge is claimable")
	}
	for name, move := range map[string]func(*Settings){
		"another scope":       func(s *Settings) { s.Computer.Generation++ },
		"not ready":           func(s *Settings) { s.Connector.Runtime.State = RuntimeUnknown },
		"runtime connector":   func(s *Settings) { s.Connector.Runtime.ConnectorGeneration++ },
		"runtime computer":    func(s *Settings) { s.Connector.Runtime.ComputerGeneration++ },
		"no challenge":        func(s *Settings) { s.Connector.Challenge = nil },
		"another challenge":   func(s *Settings) { s.Connector.Challenge.ChallengeSHA256 = strings.Repeat("9", 64) },
		"challenge runtime":   func(s *Settings) { s.Connector.Challenge.RuntimeGeneration = strings.Repeat("9", 64) },
		"challenge build":     func(s *Settings) { s.Connector.Challenge.BuildID = "other" },
		"challenge authority": func(s *Settings) { s.Connector.Challenge.ComputerGeneration++ },
	} {
		settings, scope := verifying()
		move(&settings)
		if scope.Claimable(settings) {
			t.Errorf("%s is still claimable", name)
		}
	}
}

func TestACheckBeginsOnlyOverWhatCouldBeClaimed(t *testing.T) {
	settings, scope := verifying()
	if got, ok := Beginning(settings, scope.BuildID); !ok || !got.Same(scope) {
		t.Fatal("the scope of the prepared challenge", got, ok)
	}
	if _, ok := Beginning(settings, "other"); ok {
		t.Error("another build began a check")
	}
	settings.Computer.Workspaces, settings.Computer.Verification = nil, nil
	if got, ok := Beginning(settings, scope.BuildID); !ok || got.WorkspaceID != nil || got.Same(scope) {
		t.Error("a connection without a folder has its own scope", got, ok)
	}
	for name, move := range map[string]func(*Settings){
		"no app":              func(s *Settings) { s.Connector.ChatGPTApp = nil },
		"no tunnel":           func(s *Settings) { s.Connector.TunnelID = nil },
		"no runtime":          func(s *Settings) { s.Connector.Runtime = nil },
		"no challenge":        func(s *Settings) { s.Connector.Challenge = nil },
		"unverified folder":   func(s *Settings) { s.Computer.Verification = nil },
		"runtime not ready":   func(s *Settings) { s.Connector.Runtime.State = RuntimeUnknown },
		"runtime's computer":  func(s *Settings) { s.Connector.Runtime.ComputerGeneration++ },
		"runtime's connector": func(s *Settings) { s.Connector.Runtime.ConnectorGeneration++ },
		"challenge's build":   func(s *Settings) { s.Connector.Challenge.BuildID = "other" },
	} {
		settings, scope := verifying()
		move(&settings)
		if got, ok := Beginning(settings, scope.BuildID); ok {
			t.Errorf("%s began a check over %+v", name, got)
		}
	}
}

func TestScopesAreTheSameOnlyWhenEveryPartIs(t *testing.T) {
	_, scope := verifying()
	folder := *scope.WorkspaceID
	copied := scope
	copied.WorkspaceID = &folder
	if !scope.Same(copied) {
		t.Fatal("equal folders are compared by value")
	}
	for name, move := range map[string]func(*AppScope){
		"tunnel":    func(s *AppScope) { s.TunnelID = "other" },
		"connector": func(s *AppScope) { s.ConnectorGeneration++ },
		"computer":  func(s *AppScope) { s.ComputerGeneration++ },
		"runtime":   func(s *AppScope) { s.RuntimeGeneration = "other" },
		"challenge": func(s *AppScope) { s.ChallengeSHA256 = "other" },
		"build":     func(s *AppScope) { s.BuildID = "other" },
		"folder":    func(s *AppScope) { s.WorkspaceID = nil },
		"app":       func(s *AppScope) { s.AppName = "Other" },
	} {
		moved := scope
		move(&moved)
		if scope.Same(moved) || moved.Same(scope) {
			t.Errorf("another %s is the same scope", name)
		}
	}
}

const secondFolder = "22222222-2222-4222-8222-222222222222"

// unverified is verifying over two folders whose verification is of an earlier
// Computer generation: nothing is selected, and the check is over the folder
// verified last.
func unverified() (Settings, AppScope) {
	settings, scope := verifying()
	settings.Computer.Workspaces = append(settings.Computer.Workspaces, Workspace{WorkspaceID: secondFolder})
	settings.Computer.Verification.ConfigRevision = 2
	return settings, scope
}

// boundMoves are the changes of every part of a scope but the folder selection.
func boundMoves() map[string]func(*Settings) {
	return map[string]func(*Settings){
		"computer generation":  func(s *Settings) { s.Computer.Generation++ },
		"no tunnel":            func(s *Settings) { s.Connector.TunnelID = nil },
		"another tunnel":       func(s *Settings) { other := "tunnel_other"; s.Connector.TunnelID = &other },
		"connector generation": func(s *Settings) { s.Connector.Generation++ },
		"no runtime":           func(s *Settings) { s.Connector.Runtime = nil },
		"runtime generation":   func(s *Settings) { s.Connector.Runtime.RuntimeGeneration = "other" },
		"runtime build":        func(s *Settings) { s.Connector.Runtime.BuildID = "other" },
		"challenge":            func(s *Settings) { s.Connector.Challenge.ChallengeSHA256 = strings.Repeat("9", 64) },
		"consumed challenge":   func(s *Settings) { s.Connector.Challenge = nil },
		"another app":          func(s *Settings) { s.Connector.ChatGPTApp.Name = "Other" },
		"no app":               func(s *Settings) { s.Connector.ChatGPTApp = nil },
	}
}

func TestOverFreezesTheFoldersOnlyWhereNoneIsSelected(t *testing.T) {
	settings, scope := verifying()
	if over := Over(settings, scope); !over.Selected || over.Verified != nil || over.Workspaces != nil || !over.Scope.Same(scope) {
		t.Fatal(over)
	}
	settings, scope = unverified()
	over := Over(settings, scope)
	if over.Selected || *over.Verified != *scope.WorkspaceID || !slices.Equal(over.Workspaces, []string{*scope.WorkspaceID, secondFolder}) {
		t.Fatal(over)
	}
	// What was frozen does not follow the settings.
	*settings.Computer.Verification.WorkspaceID, settings.Computer.Workspaces[1].WorkspaceID = secondFolder, "moved"
	if *over.Verified == secondFolder || over.Workspaces[1] != secondFolder {
		t.Fatal("the frozen folders moved", over)
	}
	settings.Computer.Verification = nil
	if over = Over(settings, scope); over.Selected || over.Verified != nil {
		t.Fatal(over)
	}
}

func TestJudgeKeepsACheckOverItsSelection(t *testing.T) {
	settings, scope := verifying()
	if got := Over(settings, scope).Judge(settings); got != StandingSelected {
		t.Fatal(got)
	}
	none, noFolder := verifying()
	none.Computer.Workspaces, none.Computer.Verification, noFolder.WorkspaceID = nil, nil, nil
	if got := Over(none, noFolder).Judge(none); got != StandingSelected {
		t.Fatal("no folder is a selection", got)
	}
	moves := boundMoves()
	moves["no verification"] = func(s *Settings) { s.Computer.Verification = nil }
	moves["stale verification"] = func(s *Settings) { s.Computer.Verification.ConfigRevision-- }
	moves["no folders"] = func(s *Settings) { s.Computer.Workspaces = nil }
	moves["another verified folder"] = func(s *Settings) {
		other := secondFolder
		s.Computer.Workspaces = append(s.Computer.Workspaces, Workspace{WorkspaceID: other})
		s.Computer.Verification.WorkspaceID = &other
	}
	for name, move := range moves {
		settings, scope := verifying()
		over := Over(settings, scope)
		move(&settings)
		if got := over.Judge(settings); got != StandingChanged {
			t.Error(name, got)
		}
	}
}

func TestJudgeHoldsAnUnverifiedCheckOnlyOverWhatItWasAskedOver(t *testing.T) {
	settings, scope := unverified()
	if got := Over(settings, scope).Judge(settings); got != StandingUnverified {
		t.Fatal(got)
	}
	moves := boundMoves()
	moves["folder order"] = func(s *Settings) { slices.Reverse(s.Computer.Workspaces) }
	moves["a folder more"] = func(s *Settings) {
		s.Computer.Workspaces = append(s.Computer.Workspaces, Workspace{WorkspaceID: "third"})
	}
	moves["a folder less"] = func(s *Settings) { s.Computer.Workspaces = s.Computer.Workspaces[:1] }
	moves["another last verified folder"] = func(s *Settings) {
		other := secondFolder
		s.Computer.Verification.WorkspaceID = &other
	}
	moves["no last verified folder"] = func(s *Settings) { s.Computer.Verification = nil }
	moves["a verification appears"] = func(s *Settings) { s.Computer.Verification.ConfigRevision = 3 }
	moves["no folders"] = func(s *Settings) { s.Computer.Workspaces = nil }
	for name, move := range moves {
		settings, scope := unverified()
		over := Over(settings, scope)
		move(&settings)
		if got := over.Judge(settings); got != StandingChanged {
			t.Error(name, got)
		}
	}
}
