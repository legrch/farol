package preservation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	domainjournal "github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/recovery"
)

// discovery is a discovery selection: no scope generation and no digests.
func discovery() store.PreservedRecoveryInput {
	in := observed()
	in.Selection.Current.Scope.BackendGeneration = ""
	return in
}

func snapshotOf(h *harness) {
	h.inspected = &repo.RecoveryLifecycleInspection{Scope: scope, Root: chatID}
}

func TestDiscoverObservesTheInspectedScope(t *testing.T) {
	h := &harness{}
	snapshotOf(h)
	var seen []store.PreservedRecoveryInspection
	result, err := h.service().Discover(bounded(t), DiscoverQuery{Input: discovery(), Visit: func(v store.PreservedRecoveryInspection) error { seen = append(seen, v); return nil }})
	if err != nil || result == nil || len(seen) != 1 || seen[0].Plan.Selection != input().Selection {
		t.Fatalf("Discover = %v, %v, %+v", result, err, seen)
	}
	// The diagnostic qualification closes before the observation qualifies
	// the profile again.
	requireEvents(t, h, join(sequence("qualify", "lifecycle inspect", "profile close"), claimsOpen, recheck(), recheck(), claimsClose))
}

func TestDiscoverRefusesASelectedScopeOrDigestBeforeAnyEffect(t *testing.T) {
	for name, edit := range map[string]func(*store.PreservedRecoveryInput, *harness){
		"invalid profile": func(_ *store.PreservedRecoveryInput, h *harness) {
			h.fail = map[string]error{"invalid profile": archive.Refused}
		},
		"owner":         func(in *store.PreservedRecoveryInput, _ *harness) { in.OwnerID = "" },
		"computer":      func(in *store.PreservedRecoveryInput, _ *harness) { in.ComputerID = "" },
		"build":         func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.BuildID = "other" },
		"operation":     func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.OperationID = "" },
		"host":          func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.HostLifetimeID = "" },
		"child":         func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.ChildLaunchID = "" },
		"scope profile": func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.Current.Scope.ProfileID = "p2" },
		"selected generation": func(in *store.PreservedRecoveryInput, _ *harness) {
			in.Selection.Current.Scope.BackendGeneration = "guessed"
		},
		"next profile":     func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.Next.ProfileID = "p2" },
		"next generation":  func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.Next.BackendGeneration = "" },
		"handoff digest":   func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.HandoffDigest[0] = 1 },
		"lifecycle digest": func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.LifecycleDigest[0] = 1 },
		"results digest":   func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.ResultsDigest[0] = 1 },
		"no access digest": func(in *store.PreservedRecoveryInput, _ *harness) { in.AccessDigest = [32]byte{} },
		"129 mutations": func(in *store.PreservedRecoveryInput, _ *harness) {
			in.Mutations = make([]recovery.ComputerOwnerRecord, 129)
		},
	} {
		h := &harness{}
		snapshotOf(h)
		in := discovery()
		edit(&in, h)
		if result, err := h.service().Discover(bounded(t), DiscoverQuery{Input: in, Visit: func(store.PreservedRecoveryInspection) error { return nil }}); err != archive.Refused || result != nil || len(h.events) != 0 {
			t.Errorf("%s: Discover = %v, %v after %v", name, result, err, h.events)
		}
	}
	h := &harness{}
	if _, err := h.service().Discover(bounded(t), DiscoverQuery{Input: discovery()}); err != archive.Refused || len(h.events) != 0 {
		t.Fatalf("nil visitor = %v", err)
	}
	if _, err := h.service().Discover(context.Background(), DiscoverQuery{Input: discovery(), Visit: func(store.PreservedRecoveryInspection) error { return nil }}); err != archive.Refused || len(h.events) != 0 {
		t.Fatalf("unbounded = %v", err)
	}
}

func TestDiscoverPublishesNoScopeTheSnapshotDoesNotProve(t *testing.T) {
	failure := errors.New("snapshot")
	for name, c := range map[string]struct {
		snapshot *repo.RecoveryLifecycleInspection
		fail     map[string]error
		edit     func(*store.PreservedRecoveryInput)
		want     error
		events   []string
	}{
		"inspect error": {&repo.RecoveryLifecycleInspection{Scope: scope, Root: chatID}, map[string]error{"lifecycle inspect": failure}, nil, failure, sequence("qualify", "lifecycle inspect", "profile close")},
		"no snapshot":   {nil, nil, nil, archive.Refused, sequence("qualify", "lifecycle inspect", "profile close")},
		"other profile": {&repo.RecoveryLifecycleInspection{Scope: domainjournal.Scope{ProfileID: "p2", BackendGeneration: "current"}, Root: chatID}, nil, nil, archive.Refused, sequence("qualify", "lifecycle inspect", "profile close")},
		"no generation": {&repo.RecoveryLifecycleInspection{Scope: domainjournal.Scope{ProfileID: "p1"}, Root: chatID}, nil, nil, archive.Refused, sequence("qualify", "lifecycle inspect", "profile close")},
		"other root":    {&repo.RecoveryLifecycleInspection{Scope: scope, Root: parentID}, nil, nil, archive.Refused, sequence("qualify", "lifecycle inspect", "profile close")},
		"other chat":    {&repo.RecoveryLifecycleInspection{Scope: scope, Root: chatID}, nil, func(in *store.PreservedRecoveryInput) { in.Selection.Current.ChatRoot.Inode = 9 }, archive.Refused, sequence("qualify", "profile close")},
		"other parent":  {&repo.RecoveryLifecycleInspection{Scope: scope, Root: chatID}, nil, func(in *store.PreservedRecoveryInput) { in.Selection.Current.ParentRoot.Inode = 9 }, archive.Refused, sequence("qualify", "profile close")},
		"qualify error": {&repo.RecoveryLifecycleInspection{Scope: scope, Root: chatID}, map[string]error{"qualify": failure}, nil, failure, sequence("qualify")},
		"roots error":   {&repo.RecoveryLifecycleInspection{Scope: scope, Root: chatID}, map[string]error{"roots": failure}, nil, failure, sequence("qualify", "profile close")},
		"close error":   {&repo.RecoveryLifecycleInspection{Scope: scope, Root: chatID}, map[string]error{"profile close": failure}, nil, failure, sequence("qualify", "lifecycle inspect", "profile close")},
	} {
		h := &harness{inspected: c.snapshot, fail: c.fail}
		in := discovery()
		if c.edit != nil {
			c.edit(&in)
		}
		result, err := h.service().Discover(bounded(t), DiscoverQuery{Input: in, Visit: func(store.PreservedRecoveryInspection) error { t.Fatal("visited"); return nil }})
		if result != nil || !errors.Is(err, c.want) {
			t.Errorf("%s: Discover = %v, %v", name, result, err)
		}
		if name == "close error" {
			// A close failure after a proven scope publishes nothing either.
			c.events = sequence("qualify", "lifecycle inspect", "profile close")
		}
		requireEvents(t, h, c.events)
	}
}
