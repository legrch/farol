package recovery

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/recovery"
)

func preparedInput() store.PreparedEmptyInput {
	in := input()
	in.Interrupted = nil
	in.AccessDigest = [32]byte{1}
	in.Mutations = make([]recovery.ComputerSettledRecord, 2)
	s := &in.Selection
	s.HeadDigest, s.LifecycleDigest = [32]byte{2}, [32]byte{3}
	s.Current.BackendGeneration, s.Current.BuildID, s.Current.HostLifetimeID, s.Current.ChildLaunchID = "current", "build0", "host1", "child1"
	s.HostLifetimeID, s.ChildLaunchID = "host2", "child2"
	return store.PreparedEmptyInput{Original: in, PendingSHA: [32]byte{4}, OriginalSteps: 1}
}

type profiles struct{ valid bool }

func (p profiles) Valid(recovery.RecoveryProfile) bool { return p.valid }
func (profiles) ValidPath(string) bool                 { return true }
func (profiles) Qualify(recovery.RecoveryProfile) (client.QualifiedRecoveryProfile, error) {
	return nil, errors.New("not qualified here")
}

func TestValidPrepared(t *testing.T) {
	validID := func(id string) bool { return id != "" }
	if !ValidPrepared(preparedInput(), validID, profiles{true}) {
		t.Fatal("valid selection refused")
	}
	if ValidPrepared(preparedInput(), validID, profiles{false}) {
		t.Fatal("invalid profile accepted")
	}
	for name, edit := range map[string]func(*store.PreparedEmptyInput){
		"operation":         func(in *store.PreparedEmptyInput) { in.Original.Selection.OperationID = "not-a-uuid" },
		"owner":             func(in *store.PreparedEmptyInput) { in.Original.OwnerID = "" },
		"current build":     func(in *store.PreparedEmptyInput) { in.Original.Selection.Current.BuildID = "" },
		"pending":           func(in *store.PreparedEmptyInput) { in.PendingSHA = [32]byte{} },
		"no steps":          func(in *store.PreparedEmptyInput) { in.OriginalSteps = 0 },
		"too many steps":    func(in *store.PreparedEmptyInput) { in.OriginalSteps = 1025 },
		"one mutation":      func(in *store.PreparedEmptyInput) { in.Original.Mutations = in.Original.Mutations[:1] },
		"access":            func(in *store.PreparedEmptyInput) { in.Original.AccessDigest = [32]byte{} },
		"head":              func(in *store.PreparedEmptyInput) { in.Original.Selection.HeadDigest = [32]byte{} },
		"lifecycle":         func(in *store.PreparedEmptyInput) { in.Original.Selection.LifecycleDigest = [32]byte{} },
		"other profile":     func(in *store.PreparedEmptyInput) { in.Original.Selection.Current.ProfileID = "p2" },
		"other parent":      func(in *store.PreparedEmptyInput) { in.Original.Selection.Current.ParentRoot.Inode = 9 },
		"other device":      func(in *store.PreparedEmptyInput) { in.Original.Selection.Current.ChatRoot.Device = 9 },
		"chat is parent":    func(in *store.PreparedEmptyInput) { s := &in.Original.Selection.Current; s.ChatRoot = s.ParentRoot },
		"other owner":       func(in *store.PreparedEmptyInput) { in.Original.Selection.Current.ChatRoot.OwnerUID = 0 },
		"next profile":      func(in *store.PreparedEmptyInput) { in.Original.Selection.Next.ProfileID = "p2" },
		"same generation":   func(in *store.PreparedEmptyInput) { in.Original.Selection.Next.BackendGeneration = "current" },
		"same host":         func(in *store.PreparedEmptyInput) { in.Original.Selection.HostLifetimeID = "host1" },
		"same child launch": func(in *store.PreparedEmptyInput) { in.Original.Selection.ChildLaunchID = "child1" },
	} {
		in := preparedInput()
		edit(&in)
		if ValidPrepared(in, validID, profiles{true}) {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestInspectPreparedRefusesBeforeAnyEffect(t *testing.T) {
	h := &harness{prepared: true}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	bad := preparedInput()
	bad.OriginalSteps = 0
	for name, c := range map[string]struct {
		ctx   context.Context
		in    store.PreparedEmptyInput
		visit func(store.PreparedEmptyInspection) error
	}{
		"cancelled": {cancelled, preparedInput(), func(store.PreparedEmptyInspection) error { return nil }},
		"invalid":   {context.Background(), bad, func(store.PreparedEmptyInspection) error { return nil }},
		"no visit":  {context.Background(), preparedInput(), nil},
	} {
		if result, err := h.service().InspectPrepared(c.ctx, InspectPreparedCommand{Input: c.in, Visit: c.visit}); err != handoff.Refused || result != nil {
			t.Fatalf("%s: InspectPrepared = %v, %v", name, result, err)
		}
	}
	requireEvents(t, h, nil)
}

// The first recheck refuses an unacknowledged head; the sequence up to it and
// the release order are the command's.
func TestInspectPreparedHoldsEveryClaimThroughTheFirstRecheck(t *testing.T) {
	h := &harness{prepared: true}
	result, err := h.service().InspectPrepared(context.Background(), InspectPreparedCommand{Input: preparedInput(), Visit: func(store.PreparedEmptyInspection) error { t.Fatal("visited"); return nil }})
	if result != nil || !errors.Is(err, handoff.Refused) {
		t.Fatalf("InspectPrepared = %v, %v", result, err)
	}
	requireEvents(t, h, sequence("qualify", "task", "access", "acknowledged", "results", "pending", "archived", "settled",
		"acknowledged verify", "results verify", "namespaces", "pending", "archived", "lifecycle inspect",
		"settled close", "results close", "acknowledged close", "access close", "task close", "profile close"))
}

func TestInspectPreparedRefusesTheOriginalChat(t *testing.T) {
	h := &harness{}
	_, err := h.service().InspectPrepared(context.Background(), InspectPreparedCommand{Input: preparedInput(), Visit: func(store.PreparedEmptyInspection) error { return nil }})
	if !errors.Is(err, handoff.Refused) {
		t.Fatal(err)
	}
	requireEvents(t, h, sequence("qualify", "profile close"))
}

func TestPreparedObservationRefusesAMissingHeadOrSnapshot(t *testing.T) {
	in := preparedInput()
	if v, err := PreparedObservation(in, newChatRoot, nil, &repo.RecoveryLifecycleInspection{}, repo.RecoveryResultsObservation{}, nil, nil, "observer"); err != handoff.Refused || v != (store.PreparedEmptyInspection{}) {
		t.Fatalf("missing head = %+v, %v", v, err)
	}
	if v, err := PreparedObservation(in, chatRoot, &repo.HandoffHead{}, nil, repo.RecoveryResultsObservation{}, nil, nil, "observer"); err != handoff.Refused || v != (store.PreparedEmptyInspection{}) {
		t.Fatalf("original chat = %+v, %v", v, err)
	}
}

func TestSameFilesIsDeepEqual(t *testing.T) {
	a := map[string]store.RecoveryFile{"x": {Inode: 1}}
	for name, c := range map[string]struct {
		a, b map[string]store.RecoveryFile
		want bool
	}{
		"same":        {a, map[string]store.RecoveryFile{"x": {Inode: 1}}, true},
		"both empty":  {map[string]store.RecoveryFile{}, map[string]store.RecoveryFile{}, true},
		"both nil":    {nil, nil, true},
		"nil, empty":  {nil, map[string]store.RecoveryFile{}, false},
		"other entry": {a, map[string]store.RecoveryFile{"x": {Inode: 2}}, false},
		"other name":  {a, map[string]store.RecoveryFile{"y": {Inode: 1}}, false},
		"extra":       {a, map[string]store.RecoveryFile{"x": {Inode: 1}, "y": {}}, false},
	} {
		if got := sameFiles(c.a, c.b); got != c.want {
			t.Errorf("%s: sameFiles = %v", name, got)
		}
	}
}
