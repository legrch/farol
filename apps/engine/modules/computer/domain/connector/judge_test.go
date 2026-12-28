package connector

import (
	"slices"
	"strings"
	"testing"
)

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
