package connector

import (
	"strings"
	"testing"
)

// settled is verifying with nothing unknown, whose connector can carry a check.
func settled() (Settings, string) {
	settings, scope := verifying()
	settings.Connector.AppVerificationPending, settings.Connect.OutcomeUnknown = nil, false
	return settings, scope.BuildID
}

func TestTheCausesOfACheckAreNamedInOneOrder(t *testing.T) {
	ready := CheckFacts{TunnelChosen: true, RuntimeCurrent: true, Running: true, AppChosen: true}
	for _, row := range []struct {
		name   string
		change func(*CheckFacts)
		want   error
	}{
		{"nothing wrong", func(*CheckFacts) {}, nil},
		{"no app", func(f *CheckFacts) { f.AppChosen = false }, CheckAppRequired},
		{"not running", func(f *CheckFacts) { f.Running = false }, CheckNotRunning},
		{"another runtime", func(f *CheckFacts) { f.RuntimeCurrent = false }, CheckNotRunning},
		{"no tunnel", func(f *CheckFacts) { f.TunnelChosen = false }, CheckNotSetUp},
		{"unresolved", func(f *CheckFacts) { f.Unresolved = true }, CheckUnresolved},
		{"no app and not running", func(f *CheckFacts) { f.AppChosen, f.Running = false, false }, CheckNotRunning},
		{"no app and another runtime", func(f *CheckFacts) { f.AppChosen, f.RuntimeCurrent = false, false }, CheckNotRunning},
		{"no tunnel and nothing after it", func(f *CheckFacts) { *f = CheckFacts{} }, CheckNotSetUp},
		{"unresolved and nothing else", func(f *CheckFacts) { *f = CheckFacts{Unresolved: true} }, CheckUnresolved},
	} {
		facts := ready
		row.change(&facts)
		if got := facts.Refusal(); got != row.want {
			t.Error(row.name, got, row.want)
		}
	}
}

func TestTheSettingsNameTheCause(t *testing.T) {
	other := strings.Repeat("e", 64)
	for _, row := range []struct {
		name   string
		change func(*Settings)
		want   error
	}{
		{"ready", func(*Settings) {}, nil},
		{"no app", func(s *Settings) { s.Connector.ChatGPTApp = nil }, CheckAppRequired},
		{"an app of another tunnel", func(s *Settings) { s.Connector.ChatGPTApp.TunnelID = "tunnel_other" }, CheckAppRequired},
		{"no tunnel", func(s *Settings) { s.Connector.TunnelID = nil }, CheckNotSetUp},
		{"no runtime", func(s *Settings) { s.Connector.Runtime = nil }, CheckNotRunning},
		{"an unreachable runtime", func(s *Settings) { s.Connector.Runtime.State = RuntimeUnreachable }, CheckNotRunning},
		{"another build", func(s *Settings) { s.Connector.Runtime.BuildID = other }, CheckNotRunning},
		{"another computer generation", func(s *Settings) { s.Connector.Runtime.ComputerGeneration++ }, CheckNotRunning},
		{"another connector generation", func(s *Settings) { s.Connector.Runtime.ConnectorGeneration++ }, CheckNotRunning},
		{"a runtime of unknown outcome", func(s *Settings) { s.Connector.Runtime.State = RuntimeUnknown }, CheckUnresolved},
		{"an unknown setup step", func(s *Settings) { s.Connect.OutcomeUnknown = true }, CheckUnresolved},
		{"a pending app check", func(s *Settings) { pending := true; s.Connector.AppVerificationPending = &pending }, CheckUnresolved},
		{"a settled app check", func(s *Settings) { pending := false; s.Connector.AppVerificationPending = &pending }, nil},
	} {
		settings, build := settled()
		row.change(&settings)
		facts := SavedCheckFacts(settings, build)
		if facts.Running {
			t.Fatal(row.name, "the settings say that the client runs")
		}
		facts.Running = true
		if got := facts.Refusal(); got != row.want {
			t.Error(row.name, got, row.want)
		}
	}
}

func TestACheckIsForOneFolder(t *testing.T) {
	first, second, gone := "first", "second", "gone"
	both := []Workspace{{WorkspaceID: first}, {WorkspaceID: second}}
	for _, row := range []struct {
		name     string
		computer Computer
		want     *string
	}{
		{"no folder", Computer{Generation: 2}, nil},
		{"no folder and an old verification", Computer{Verification: &Verification{WorkspaceID: &gone}}, nil},
		{"the current selection", Computer{Generation: 2, Workspaces: both, Verification: &Verification{ConfigRevision: 2, WorkspaceID: &second}}, &second},
		{"the folder verified last", Computer{Generation: 2, Workspaces: both, Verification: &Verification{ConfigRevision: 1, WorkspaceID: &second}}, &second},
		{"a verified folder that is gone", Computer{Generation: 2, Workspaces: both, Verification: &Verification{ConfigRevision: 1, WorkspaceID: &gone}}, &first},
		{"a verification of no folder", Computer{Generation: 2, Workspaces: both, Verification: &Verification{ConfigRevision: 2}}, &first},
		{"never verified", Computer{Generation: 2, Workspaces: both}, &first},
	} {
		if got := row.computer.CheckFolder(); !same(got, row.want) {
			t.Error(row.name, got)
		}
	}
}

func TestARuntimeIsChallengedByItsOwnChallengeOnly(t *testing.T) {
	for name, change := range map[string]func(*Connector){
		"no challenge":     func(c *Connector) { c.Challenge = nil },
		"no runtime":       func(c *Connector) { c.Runtime = nil },
		"another build":    func(c *Connector) { c.Challenge.BuildID = "other" },
		"another runtime":  func(c *Connector) { c.Challenge.RuntimeGeneration = "other" },
		"another computer": func(c *Connector) { c.Challenge.ComputerGeneration++ },
		"":                 func(*Connector) {},
	} {
		settings, _ := settled()
		change(&settings.Connector)
		if got := settings.Connector.Challenged(); got != (name == "") {
			t.Error(name, got)
		}
	}
}
