package connector

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

func TestShouldResumeAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "resume", func(t *testing.T, input struct {
		Launch launchRow     `json:"launch"`
		Saved  restorableRow `json:"saved"`
	}) any {
		return map[string]any{"resume": ShouldResume(input.Launch.launch(), input.Saved.restorable())}
	})
}

func TestRenewalOrderAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "order", func(t *testing.T, input struct {
		Saved   restorableRow `json:"saved"`
		BuildID string        `json:"buildId"`
	}) any {
		order, resume := RenewalOrder(input.Saved.Settings.value(), input.BuildID, false)
		if !resume {
			t.Fatal("an admitted resume was skipped")
		}
		return map[string]any{"order": order}
	})
}

// ShouldResume never admits this, so no row reaches it.
func TestRenewalOrderSkipsFoldersWithoutASelection(t *testing.T) {
	folder := Settings{Computer: Computer{Workspaces: []Workspace{{WorkspaceID: "folder"}}}}
	for _, verified := range []*snapshot.Verification{nil, {BuildID: "old"}} {
		folder.Computer.Verification = verified
		for _, checked := range []bool{false, true} {
			if order, resume := RenewalOrder(folder, "new", checked); resume || !slices.Equal(order, nil) {
				t.Fatalf("%v %v", order, resume)
			}
		}
	}
}

// owed is a connection Farol drained over one checked folder.
func owed() (Launch, Restorable) {
	tunnel, selected, reason := "tunnel", "written", drainedForVerification
	root := &RootIdentity{
		Device: "1",
		Inode:  "2",
	}
	return Launch{
		Environment:      "preview",
		BuildEnvironment: "preview",
		PreviousRunClean: true,
	}, Restorable{
		ComputerReachable: snapshot.Reachable,
		Settings: Settings{
			Computer: Computer{Generation: 7,
				Workspaces: []Workspace{{WorkspaceID: selected, RootIdentity: root}},
				Verification: &snapshot.Verification{
					BuildID:        "new",
					ConfigRevision: 7,
					WorkspaceID:    &selected,
				}},
			Connector: Connector{
				Generation:   3,
				TunnelID:     &tunnel,
				TunnelClient: &TunnelClient{},
				Credential:   CredentialStored,
				Runtime: &Runtime{
					RuntimeObservation: RuntimeObservation{
						State:              RuntimeUnreachable,
						ComputerGeneration: 7,
					},
					ConnectorGeneration: 3,
				},
			},
			Connect: Readiness{Unavailable: &reason},
		},
	}
}

func TestEveryStateOfAResume(t *testing.T) {
	restore, keep := &Checked{Restore: true}, &Checked{}
	for _, row := range []struct {
		name      string
		change    func(*Launch, *Restorable)
		resumable bool
		resume    bool
	}{
		{"drained by Farol", func(*Launch, *Restorable) {}, true, true},
		{"ready", func(_ *Launch, s *Restorable) {
			s.Settings.Connector.Runtime.State, s.Settings.Connect.Unavailable = RuntimeReady, nil
		}, true, true},
		{"no folders", func(_ *Launch, s *Restorable) {
			s.Settings.Computer.Workspaces, s.Settings.Computer.Verification = nil, nil
		}, true, true},
		{"unreachable for another reason", func(_ *Launch, s *Restorable) { s.Settings.Connect.Unavailable = nil }, false, false},
		{"stopped by the owner", func(_ *Launch, s *Restorable) { s.Settings.Connector.Runtime = nil }, false, false},
		{"process unknown", func(_ *Launch, s *Restorable) {
			s.Settings.Connector.Runtime.State = RuntimeUnknown
		}, false, false},
		{"connection unknown", func(_ *Launch, s *Restorable) { s.Settings.Connect.OutcomeUnknown = true }, false, false},
		{"older connector generation", func(_ *Launch, s *Restorable) { s.Settings.Connector.Generation++ }, false, false},
		{"older approval generation", func(_ *Launch, s *Restorable) { s.Settings.Computer.Generation++ }, false, false},
		{"no key", func(_ *Launch, s *Restorable) { s.Settings.Connector.Credential = "" }, false, false},
		{"no tunnel", func(_ *Launch, s *Restorable) { s.Settings.Connector.TunnelID = nil }, false, false},
		{"no client", func(_ *Launch, s *Restorable) { s.Settings.Connector.TunnelClient = nil }, false, false},
		{"task route", func(_ *Launch, s *Restorable) { s.TaskRoute = true }, false, false},
		{"undelivered edit", func(_ *Launch, s *Restorable) { s.PendingEdit = true }, false, false},
		{"unknown file mark", func(_ *Launch, s *Restorable) { s.ComputerUnknown = true }, true, false},
		{"Computer not reached", func(_ *Launch, s *Restorable) { s.ComputerReachable = snapshot.ReachUnknown }, true, false},
		{"no verification", func(_ *Launch, s *Restorable) { s.Settings.Computer.Verification = nil }, true, false},
		{"verification of an older approval", func(_ *Launch, s *Restorable) {
			s.Settings.Computer.Verification.ConfigRevision = 6
		}, true, false},
		{"selected folder unbound", func(_ *Launch, s *Restorable) {
			s.Settings.Computer.Workspaces[0].RootIdentity = nil
		}, true, false},
		{"another build identity", func(l *Launch, _ *Restorable) { l.Environment = "dev" }, true, false},
		{"unclean run", func(l *Launch, _ *Restorable) { l.PreviousRunClean = false }, true, false},
		{"successor of a lost core", func(l *Launch, _ *Restorable) { l.PreviousRunClean, l.Successor = false, true }, true, true},
		{"successor after the owner's Stop", func(l *Launch, s *Restorable) {
			l.PreviousRunClean, l.Successor, s.Settings.Connector.Runtime = false, true, nil
		}, false, false},
		{"successor without a stored key", func(l *Launch, s *Restorable) {
			l.PreviousRunClean, l.Successor, s.Settings.Connector.Credential = false, true, ""
		}, false, false},
		{"successor over an unknown process", func(l *Launch, s *Restorable) {
			l.PreviousRunClean, l.Successor, s.Settings.Connector.Runtime.State = false, true, RuntimeUnknown
		}, false, false},
		{"unclean run, check without a stop", func(l *Launch, _ *Restorable) {
			l.PreviousRunClean, l.Checked = false, keep
		}, true, false},
		{"unclean run, stopped for the check", func(l *Launch, _ *Restorable) {
			l.PreviousRunClean, l.Checked = false, restore
		}, true, true},
		{"clean run, check without a stop", func(l *Launch, _ *Restorable) { l.Checked = keep }, true, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			launch, saved := owed()
			row.change(&launch, &saved)
			if got := Resumable(saved); got != row.resumable {
				t.Errorf("resumable %v", got)
			}
			if got := ShouldResume(launch, saved); got != row.resume {
				t.Errorf("resume %v", got)
			}
		})
	}
}

func TestRenewalOrderAfterTheMarkedFoldersCheck(t *testing.T) {
	_, saved := owed()
	folder := func(id, build string) Workspace {
		w := Workspace{
			WorkspaceID: id,
			RootIdentity: &RootIdentity{
				Device: "1",
				Inode:  id,
			},
		}
		if build != "" {
			w.AccessCheck = &AccessCheck{BuildID: build}
		}
		return w
	}
	computer := &saved.Settings.Computer
	unbound := folder("unbound", "old")
	unbound.RootIdentity = nil
	for _, row := range []struct {
		name    string
		folders []Workspace
		after   []string
		plain   []string
	}{
		{"alone", []Workspace{folder("written", "new")}, []string{}, []string{}},
		{"a stale folder, and no selected one again",
			[]Workspace{folder("written", "old"), folder("stale", "old"), folder("current", "new")},
			[]string{"stale"}, []string{}},
		{"an unchecked and an unbound folder",
			[]Workspace{folder("written", "new"), folder("unchecked", ""), unbound}, []string{}, []string{}},
	} {
		t.Run(row.name, func(t *testing.T) {
			computer.Workspaces = row.folders
			for checked, want := range map[bool][]string{
				true:  row.after,
				false: row.plain,
			} {
				got, resume := RenewalOrder(saved.Settings, "new", checked)
				if !resume || !slices.Equal(got, want) {
					t.Errorf("checked %v: %v %v", checked, got, resume)
				}
			}
		})
	}
}

func TestPlanIsTheAdmittedResumeAndItsFolders(t *testing.T) {
	launch, saved := owed()
	if order, resumes := Plan(launch, saved, "new"); !resumes || len(order) != 0 {
		t.Fatalf("same build: %v %v", order, resumes)
	}
	if order, resumes := Plan(launch, saved, "newer"); !resumes || !slices.Equal(order, []string{"written"}) {
		t.Fatalf("new build: %v %v", order, resumes)
	}
	launch.PreviousRunClean = false
	if order, resumes := Plan(launch, saved, "new"); resumes || order != nil {
		t.Fatalf("unclean: %v %v", order, resumes)
	}
}

func TestTwoFailedChecksSpendAMark(t *testing.T) {
	var mark Reverify
	for at, want := range []bool{false, true} {
		mark.Failed("WORKSPACE_DENIED", true)
		if mark.Spent() != want {
			t.Fatalf("after %d: %+v", at+1, mark)
		}
	}
}

func TestACheckThatLostToAnotherWriteCostsNothingThreeTimes(t *testing.T) {
	var mark Reverify
	for range 3 {
		mark.Failed(movedCode, true)
	}
	if mark.Attempts != 0 || mark.Moved != 3 {
		t.Fatalf("%+v", mark)
	}
	mark.Failed(movedCode, true)
	mark.Failed(movedCode, true)
	if !mark.Spent() || mark.Moved != 3 {
		t.Fatalf("%+v", mark)
	}
}

// The refusal alone is also the held reservation's, over an unmoved document.
func TestARefusalOverAnUnmovedDocumentIsAnAttempt(t *testing.T) {
	var mark Reverify
	mark.Failed(movedCode, false)
	if mark.Attempts != 1 || mark.Moved != 0 {
		t.Fatalf("%+v", mark)
	}
}

func TestSpendEndsTheAttempts(t *testing.T) {
	var mark Reverify
	mark.Spend()
	if !mark.Spent() {
		t.Fatalf("%+v", mark)
	}
}

func TestOnlyAFailedCheckOrAnUnconfirmedStopIsOver(t *testing.T) {
	for check, over := range map[FolderCheck]bool{
		"":              false,
		CheckingFolder:  false,
		WaitingFolder:   false,
		FailedFolder:    true,
		StopUnconfirmed: true,
	} {
		if (Reverify{Check: check}).Over() != over {
			t.Fatalf("%q", check)
		}
	}
}
