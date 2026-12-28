package recovery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func preparedInput() PreparedEmptyInput {
	profile := RecoveryProfile{ProfileID: "p1", Root: "/private/tmp/Farol Dev/farol-state/go-core", Device: 1, Inode: 2}
	parent := journal.Root{Device: 1, Inode: 2, OwnerUID: 501}
	in := EmptyRecoveryInput{Profile: profile, OwnerID: "owner", ComputerID: "computer", AccessDigest: [32]byte{1}, Mutations: make([]ComputerSettledRecord, 2)}
	s := &in.Selection
	s.OperationID, s.HeadDigest, s.LifecycleDigest = "0123abcd-4567-89ab-cdef-0123456789ab", [32]byte{2}, [32]byte{3}
	s.Current.ProfileID, s.Current.ParentRoot, s.Current.ChatRoot = "p1", parent, journal.Root{Device: 1, Inode: 3, OwnerUID: 501}
	s.Current.BackendGeneration, s.Current.BuildID, s.Current.HostLifetimeID, s.Current.ChildLaunchID = "current", "build0", "host1", "child1"
	s.Next = journal.Scope{ProfileID: "p1", BackendGeneration: "next"}
	s.BuildID, s.HostLifetimeID, s.ChildLaunchID = "build", "host2", "child2"
	return PreparedEmptyInput{Original: in, PendingSHA: [32]byte{4}, OriginalSteps: 1}
}

func named(id string) bool { return id != "" }

// prepared is both steps, as the inspection asks them.
func prepared(in PreparedEmptyInput, validProfile bool) bool {
	return PreparedNamed(in, named) && PreparedPinned(in, validProfile)
}

func TestPreparedNamed(t *testing.T) {
	if !PreparedNamed(preparedInput(), named) {
		t.Fatal("spelled selection refused")
	}
	for n := range 12 {
		asked := 0
		if PreparedNamed(preparedInput(), func(string) bool { asked++; return asked != n+1 }) || asked != n+1 {
			t.Errorf("identifier %d: accepted or %d asked", n, asked)
		}
	}
	in := preparedInput()
	in.Original.Selection.OperationID = "not-a-uuid"
	if PreparedNamed(in, named) {
		t.Fatal("another operation spelling accepted")
	}
}

func TestPreparedPinned(t *testing.T) {
	if !prepared(preparedInput(), true) {
		t.Fatal("valid selection refused")
	}
	if prepared(preparedInput(), false) {
		t.Fatal("invalid profile accepted")
	}
	for name, edit := range map[string]func(*PreparedEmptyInput){
		"operation":         func(in *PreparedEmptyInput) { in.Original.Selection.OperationID = "not-a-uuid" },
		"owner":             func(in *PreparedEmptyInput) { in.Original.OwnerID = "" },
		"current build":     func(in *PreparedEmptyInput) { in.Original.Selection.Current.BuildID = "" },
		"pending":           func(in *PreparedEmptyInput) { in.PendingSHA = [32]byte{} },
		"no steps":          func(in *PreparedEmptyInput) { in.OriginalSteps = 0 },
		"too many steps":    func(in *PreparedEmptyInput) { in.OriginalSteps = 1025 },
		"one mutation":      func(in *PreparedEmptyInput) { in.Original.Mutations = in.Original.Mutations[:1] },
		"access":            func(in *PreparedEmptyInput) { in.Original.AccessDigest = [32]byte{} },
		"head":              func(in *PreparedEmptyInput) { in.Original.Selection.HeadDigest = [32]byte{} },
		"lifecycle":         func(in *PreparedEmptyInput) { in.Original.Selection.LifecycleDigest = [32]byte{} },
		"other profile":     func(in *PreparedEmptyInput) { in.Original.Selection.Current.ProfileID = "p2" },
		"other parent":      func(in *PreparedEmptyInput) { in.Original.Selection.Current.ParentRoot.Inode = 9 },
		"other device":      func(in *PreparedEmptyInput) { in.Original.Selection.Current.ChatRoot.Device = 9 },
		"chat is parent":    func(in *PreparedEmptyInput) { s := &in.Original.Selection.Current; s.ChatRoot = s.ParentRoot },
		"other owner":       func(in *PreparedEmptyInput) { in.Original.Selection.Current.ChatRoot.OwnerUID = 0 },
		"next profile":      func(in *PreparedEmptyInput) { in.Original.Selection.Next.ProfileID = "p2" },
		"same generation":   func(in *PreparedEmptyInput) { in.Original.Selection.Next.BackendGeneration = "current" },
		"same host":         func(in *PreparedEmptyInput) { in.Original.Selection.HostLifetimeID = "host1" },
		"same child launch": func(in *PreparedEmptyInput) { in.Original.Selection.ChildLaunchID = "child1" },
	} {
		in := preparedInput()
		edit(&in)
		if prepared(in, true) {
			t.Errorf("%s: accepted", name)
		}
	}
}
