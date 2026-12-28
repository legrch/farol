package recovery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestDiscoverable(t *testing.T) {
	discovery := func() PreservedRecoveryInput {
		in := PreservedRecoveryInput{Profile: RecoveryProfile{ProfileID: "p1", Root: "/private/tmp/Farol Dev/farol-state/go-core"}, OwnerID: "owner", ComputerID: "computer", AccessDigest: [32]byte{1}}
		in.Selection = PreservedRecoverySelection{OperationID: "operation", BuildID: "build", HostLifetimeID: "host", ChildLaunchID: "child",
			Current: PreservedRecoveryBinding{Scope: journal.Scope{ProfileID: "p1"}}, Next: journal.Scope{ProfileID: "p1", BackendGeneration: "next"}}
		return in
	}
	named := func(id string) bool { return id != "" }
	if !Discoverable(discovery(), true, named, "build") {
		t.Fatal("discovery selection refused")
	}
	if Discoverable(discovery(), false, named, "build") {
		t.Fatal("invalid profile accepted")
	}
	for name, edit := range map[string]func(*PreservedRecoveryInput){
		"root":                func(in *PreservedRecoveryInput) { in.Profile.Root = "/elsewhere" },
		"owner":               func(in *PreservedRecoveryInput) { in.OwnerID = "" },
		"computer":            func(in *PreservedRecoveryInput) { in.ComputerID = "" },
		"build":               func(in *PreservedRecoveryInput) { in.Selection.BuildID = "other" },
		"operation":           func(in *PreservedRecoveryInput) { in.Selection.OperationID = "" },
		"host":                func(in *PreservedRecoveryInput) { in.Selection.HostLifetimeID = "" },
		"child":               func(in *PreservedRecoveryInput) { in.Selection.ChildLaunchID = "" },
		"scope profile":       func(in *PreservedRecoveryInput) { in.Selection.Current.Scope.ProfileID = "p2" },
		"selected generation": func(in *PreservedRecoveryInput) { in.Selection.Current.Scope.BackendGeneration = "guessed" },
		"next profile":        func(in *PreservedRecoveryInput) { in.Selection.Next.ProfileID = "p2" },
		"next generation":     func(in *PreservedRecoveryInput) { in.Selection.Next.BackendGeneration = "" },
		"handoff digest":      func(in *PreservedRecoveryInput) { in.Selection.HandoffDigest[0] = 1 },
		"lifecycle digest":    func(in *PreservedRecoveryInput) { in.Selection.LifecycleDigest[0] = 1 },
		"results digest":      func(in *PreservedRecoveryInput) { in.Selection.ResultsDigest[0] = 1 },
		"no access digest":    func(in *PreservedRecoveryInput) { in.AccessDigest = [32]byte{} },
		"129 mutations":       func(in *PreservedRecoveryInput) { in.Mutations = make([]ComputerOwnerRecord, PreservedMutations+1) },
	} {
		in := discovery()
		edit(&in)
		if Discoverable(in, true, named, "build") {
			t.Errorf("%s: accepted", name)
		}
	}
}
