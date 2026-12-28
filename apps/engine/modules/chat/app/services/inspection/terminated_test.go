package inspection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// terminatedFixture is a validated-shape selection and its joinable
// observations, with an earlier consumed lifetime when ancestor is set. These
// are metadata values, not native storage or live origin evidence.
func terminatedFixture(ancestor bool) (store.TerminatedProfileInput, *harness) {
	parent := journal.Root{Device: 11, Inode: 12, OwnerUID: 20}
	root := journal.Root{Device: 11, Inode: 13, OwnerUID: 20}
	b := handoff.Binding{ProfileID: profile.ProfileID, BackendGeneration: "current", BuildID: "build", HostLifetimeID: "host", ChildLaunchID: "child", ParentRoot: parent, ChatRoot: root}
	p := handoff.Publication{Binding: b, HandoffID: "original", ReceiptDigest: [32]byte{3}}
	in := store.TerminatedProfileInput{Profile: profile, Publication: p, KnownACKDigest: [32]byte{4}, OwnerID: "owner", ComputerID: "computer", AccessDigest: [32]byte{5}, Mutations: make([]recovery.ComputerSettledRecord, 2)}
	w := journal.RetirementWrite{Scope: journal.Scope{ProfileID: profile.ProfileID, BackendGeneration: b.BackendGeneration}, Root: root, Revision: 1, Turns: []journal.RetirementTurn{}}
	zero := 0
	record := handoff.Record{Version: 1, Stage: handoff.Terminated, Origin: handoff.LiveOwner, Publication: p,
		Receipt: journal.RetirementReceipt{Write: w, PublicationDigest: p.ReceiptDigest}, ACK: &handoff.ACK{Publication: p},
		Terminal: &handoff.Terminal{Publication: p, KnownACKDigest: in.KnownACKDigest, Kind: handoff.NormalExit, StopMode: handoff.GracefulStop, ExitCode: &zero}}
	steps, incarnations := 3, []string{b.BackendGeneration}
	if ancestor {
		steps, incarnations = 7, []string{"previous", b.BackendGeneration}
	}
	return in, &harness{
		h: repo.TerminatedHandoffObservation{Scope: w.Scope, ParentRoot: parent, ChatRoot: root, Publication: p, HeadStage: record.Stage, HeadDigest: [32]byte{6}, Steps: steps,
			Head: &handoff.Head{Record: &record, Digest: [32]byte{6}, EmptyRetirementChain: true}},
		l: repo.RecoveryLifecycleObservation{Scope: w.Scope, Root: root, SnapshotDigest: p.ReceiptDigest, Revision: 1, Incarnations: incarnations, Retirement: &w},
		r: repo.RecoveryResultsObservation{Scope: w.Scope, Root: root, StorageRoot: journal.Root{Device: root.Device, Inode: 14, OwnerUID: root.OwnerUID}, ClaimDigest: [32]byte{7}},
	}
}

var (
	terminatedOpen  = []string{"qualify", "task", "access", "handoff", "lifecycle", "results", "settled"}
	terminatedCheck = []string{"handoff verify", "lifecycle verify", "results verify", "namespaces"}
	terminatedClose = []string{"settled close", "results close", "lifecycle close", "handoff close", "access close", "task close", "profile close"}
)

func events(parts ...[]string) []string {
	var all []string
	for _, part := range parts {
		all = append(all, part...)
	}
	return all
}

func TestTerminatedHoldsEveryClaimAcrossTwoRechecks(t *testing.T) {
	if _, ok := any(recovery.TerminatedProfileInspection{}).(repo.CleanRetirement); ok {
		t.Fatal("storage observation grants original retirement proof")
	}
	for _, ancestor := range []bool{false, true} {
		in, h := terminatedFixture(ancestor)
		if err := h.Validate(*h.h.Head.Record); err != nil {
			t.Fatal("fixture record is not canonical", err)
		}
		var seen []recovery.TerminatedProfileInspection
		result, err := h.service().Terminated(context.Background(), TerminatedQuery{Input: in, Visit: func(v recovery.TerminatedProfileInspection) error {
			h.record("visit")
			seen = append(seen, v)
			return nil
		}})
		if err != nil || result == nil || len(seen) != 1 {
			t.Fatal(err, len(seen))
		}
		requireEvents(t, h, events(terminatedOpen, terminatedCheck, []string{"visit"}, terminatedCheck, terminatedClose)...)
		v := seen[0]
		want := recovery.TerminatedProfileInspection{Scope: h.h.Scope, Computer: computerRoot, Chat: chatRoot, Task: taskRoot, Access: recovery.ComputerAccessInspection{Digest: [32]byte{5}}, Retained: recovery.ComputerSettledInspection{LockInode: 1},
			HandoffDigest: [32]byte{6}, HandoffSteps: h.h.Steps, LifecycleDigest: in.Publication.ReceiptDigest, ResultClaimDigest: [32]byte{7}}
		if v != want {
			t.Fatalf("visited %+v", v)
		}
	}
}

func TestTerminatedSelectionRefusesBeforeAnyEffect(t *testing.T) {
	for _, kind := range []string{"profile", "owner", "computer", "generation", "host", "child", "build", "handoff", "parent", "chat", "uid", "receipt", "ack", "access", "one-mutation", "three-mutations", "invalid-profile"} {
		t.Run(kind, func(t *testing.T) {
			in, h := terminatedFixture(false)
			switch kind {
			case "profile":
				in.Profile.ProfileID = "other"
			case "owner":
				in.OwnerID = ""
			case "computer":
				in.ComputerID = ""
			case "generation":
				in.Publication.Binding.BackendGeneration = " "
			case "host":
				in.Publication.Binding.HostLifetimeID = ""
			case "child":
				in.Publication.Binding.ChildLaunchID = ""
			case "build":
				in.Publication.Binding.BuildID = "build-other"
			case "handoff":
				in.Publication.HandoffID = ""
			case "parent":
				in.Publication.Binding.ParentRoot.Inode++
			case "chat":
				in.Publication.Binding.ChatRoot = in.Publication.Binding.ParentRoot
			case "uid":
				in.Publication.Binding.ChatRoot.OwnerUID++
			case "receipt":
				in.Publication.ReceiptDigest = [32]byte{}
			case "ack":
				in.KnownACKDigest = [32]byte{}
			case "access":
				in.AccessDigest = [32]byte{}
			case "one-mutation":
				in.Mutations = in.Mutations[:1]
			case "three-mutations":
				in.Mutations = append(in.Mutations, recovery.ComputerSettledRecord{})
			case "invalid-profile":
				in.Profile.Device, in.Publication.Binding.ParentRoot.Device, in.Publication.Binding.ChatRoot.Device = 0, 0, 0
			}
			if h.service().deps.Rules.Terminated(in) {
				t.Fatal("invalid selection admitted")
			}
			calls := 0
			if _, err := h.service().Terminated(context.Background(), TerminatedQuery{Input: in, Visit: func(recovery.TerminatedProfileInspection) error { calls++; return nil }}); err != handoff.Refused || calls != 0 {
				t.Fatal("invalid selection passed the pre-native guard", err)
			}
			requireEvents(t, h)
		})
	}
	in, h := terminatedFixture(false)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, ctx := range []context.Context{nil, cancelled} {
		if _, err := h.service().Terminated(ctx, TerminatedQuery{Input: in, Visit: func(recovery.TerminatedProfileInspection) error { t.Fatal("cancelled visitor"); return nil }}); err != handoff.Refused {
			t.Fatal(err)
		}
	}
	if _, err := h.service().Terminated(context.Background(), TerminatedQuery{Input: in}); err != handoff.Refused {
		t.Fatal("missing visitor reached qualification", err)
	}
	requireEvents(t, h)
}

func TestTerminatedRefusesAnotherChatAfterQualification(t *testing.T) {
	in, h := terminatedFixture(false)
	moved := chatRoot
	moved.Inode++
	h.chat = &moved
	if _, err := h.service().Terminated(context.Background(), TerminatedQuery{Input: in, Visit: func(recovery.TerminatedProfileInspection) error { return nil }}); !errors.Is(err, handoff.Refused) {
		t.Fatal(err)
	}
	requireEvents(t, h, "qualify", "profile close")
}

func TestTerminatedRefusesUnjoinedObservations(t *testing.T) {
	for _, kind := range []string{"scope", "parent", "chat-root", "publication", "head", "record", "nonempty-prefix", "head-digest", "zero-head", "stage", "consumption", "next", "attempt", "few-steps", "many-steps", "step-shape", "missing-terminal", "empty-terminal", "wrong-ack", "forced", "nonzero-exit", "signal", "profile", "invalid-record", "missing-retirement", "retirement-bytes", "lifecycle-sha", "lifecycle-scope", "lifecycle-root", "revision", "missing-history", "extra-history", "wrong-history", "result-scope", "result-root", "result-count", "result-claim", "result-storage", "result-uid", "result-device"} {
		t.Run(kind, func(t *testing.T) {
			in, h := terminatedFixture(true)
			switch kind {
			case "scope":
				h.h.Scope.BackendGeneration = "other"
			case "parent":
				h.h.ParentRoot.Inode++
			case "chat-root":
				h.h.ChatRoot.Inode++
			case "publication":
				h.h.Publication.Binding.ChildLaunchID = "other"
			case "head":
				h.h.Head = nil
			case "record":
				h.h.Head.Record = nil
			case "nonempty-prefix":
				h.h.Head.EmptyRetirementChain = false
			case "head-digest":
				h.h.Head.Digest[0]++
			case "zero-head":
				h.h.Head.Digest, h.h.HeadDigest = [32]byte{}, [32]byte{}
			case "stage":
				h.h.HeadStage = handoff.Consumed
			case "consumption":
				h.h.Head.Record.Consumption = &handoff.Consumption{}
			case "next":
				h.h.NextBinding = in.Publication.Binding
			case "attempt":
				h.h.AttemptID = "next"
			case "few-steps":
				h.h.Steps = -1
			case "many-steps":
				h.h.Steps = 1027
			case "step-shape":
				h.h.Steps = 5
			case "missing-terminal":
				h.h.Head.Record.Terminal = nil
			case "empty-terminal":
				h.h.Head.Record.Terminal = &handoff.Terminal{}
			case "forced":
				h.h.Head.Record.Terminal.StopMode = handoff.ForcedStop
			case "nonzero-exit":
				one := 1
				h.h.Head.Record.Terminal.ExitCode = &one
			case "signal":
				h.h.Head.Record.Terminal.Signal = "SIGTERM"
			case "profile":
				other := chatRoot
				other.ProfileID = "other"
				h.chat = &other
			case "wrong-ack":
				h.h.Head.Record.Terminal.KnownACKDigest[0]++
			case "invalid-record":
				h.fail = map[string]error{"validate": errors.New("invalid record")}
			case "missing-retirement":
				h.l.Retirement = nil
			case "retirement-bytes":
				w := journal.CopyRetirement(*h.l.Retirement)
				w.Root.Inode++
				h.l.Retirement = &w
			case "lifecycle-sha":
				h.l.SnapshotDigest[0]++
			case "lifecycle-scope":
				h.l.Scope.BackendGeneration = "other"
			case "lifecycle-root":
				h.l.Root.Inode++
			case "revision":
				h.l.Revision++
			case "missing-history":
				h.l.Incarnations = []string{"current"}
			case "extra-history":
				h.l.Incarnations = append(h.l.Incarnations, "extra")
			case "wrong-history":
				h.l.Incarnations[len(h.l.Incarnations)-1] = "other"
			case "result-scope":
				h.r.Scope.BackendGeneration = "other"
			case "result-root":
				h.r.Root.Inode++
			case "result-count":
				h.r.ResultCount = 1
			case "result-claim":
				h.r.ClaimDigest = [32]byte{}
			case "result-storage":
				h.r.StorageRoot = h.r.Root
			case "result-uid":
				h.r.StorageRoot.OwnerUID++
			case "result-device":
				h.r.StorageRoot.Device++
			}
			if _, err := h.service().Terminated(context.Background(), TerminatedQuery{Input: in, Visit: func(recovery.TerminatedProfileInspection) error { t.Fatal("unjoined observation visited"); return nil }}); !errors.Is(err, handoff.Refused) {
				t.Fatal("unjoined or stale observation accepted", err)
			}
			requireEvents(t, h, "qualify", "task", "access", "handoff", "lifecycle", "results", "results close", "lifecycle close", "handoff close", "access close", "task close", "profile close")
		})
	}
}

// The visitor's error and every failed recheck or close join the result; a
// root that moved under the visitor refuses at the second recheck.
func TestTerminatedJoinsVisitorRecheckAndCloseErrors(t *testing.T) {
	visitErr, closeErr, observeErr := errors.New("visitor"), errors.New("close"), errors.New("observation")
	for _, c := range []struct {
		name   string
		change func(*harness)
		visit  error
		want   []error
		events []string
	}{
		{"visitor", func(*harness) {}, visitErr, []error{visitErr}, events(terminatedOpen, terminatedCheck, []string{"visit"}, terminatedCheck, terminatedClose)},
		{"moved", func(h *harness) { h.movedAfter = 3 }, nil, []error{handoff.Refused}, events(terminatedOpen, terminatedCheck, []string{"visit"}, terminatedClose)},
		{"computer-moved", func(h *harness) { h.computerMovedAfter = 3 }, nil, []error{handoff.Refused}, events(terminatedOpen, terminatedCheck, []string{"visit"}, terminatedClose)},
		{"first-recheck", func(h *harness) { h.fail = map[string]error{"namespaces": visitErr} }, nil, []error{visitErr}, events(terminatedOpen, terminatedCheck, terminatedClose)},
		{"closes", func(h *harness) {
			h.fail = map[string]error{"results close": closeErr, "handoff close": closeErr, "profile close": closeErr}
		}, nil, []error{closeErr}, events(terminatedOpen, terminatedCheck, []string{"visit"}, terminatedCheck, terminatedClose)},
		{"observation", func(h *harness) { h.fail = map[string]error{"lifecycle observation": observeErr} }, nil, []error{observeErr}, []string{"qualify", "task", "access", "handoff", "lifecycle", "results", "results close", "lifecycle close", "handoff close", "access close", "task close", "profile close"}},
		{"claim", func(h *harness) { h.fail = map[string]error{"results": observeErr} }, nil, []error{observeErr}, []string{"qualify", "task", "access", "handoff", "lifecycle", "results", "lifecycle close", "handoff close", "access close", "task close", "profile close"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in, h := terminatedFixture(false)
			c.change(h)
			_, err := h.service().Terminated(context.Background(), TerminatedQuery{Input: in, Visit: func(recovery.TerminatedProfileInspection) error { h.record("visit"); return c.visit }})
			for _, want := range c.want {
				if !errors.Is(err, want) {
					t.Fatalf("%v does not join %v", err, want)
				}
			}
			requireEvents(t, h, c.events...)
		})
	}
}

// The peer receives a copy of the selected mutations, never the caller's
// backing array.
func TestTerminatedCopiesTheSelectedMutations(t *testing.T) {
	in, h := terminatedFixture(false)
	in.Mutations[0].Key = "selected"
	if _, err := h.service().Terminated(context.Background(), TerminatedQuery{Input: in, Visit: func(recovery.TerminatedProfileInspection) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	in.Mutations[0].Key = "changed"
	if len(h.settled) != 2 || h.settled[0].Key != "selected" {
		t.Fatal("the peer shares the caller's selection", h.settled)
	}
}
