package preservation

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

// harness fakes every preservation port and records each effect in order, so
// a test pins the exact acquisition, recheck, effect and close sequence.
type harness struct {
	events []string
	fail   map[string]error
	// owners selects the owner mutation inspection instead of the closed empty
	// one.
	owners bool
	// inspected is the lifecycle snapshot discovery reads.
	inspected *port.RecoveryLifecycleInspection
	// started is the preservation's failure after its first effect began.
	started error
}

func (h *harness) record(event string) error {
	h.events = append(h.events, event)
	return h.fail[event]
}

var (
	profile      = port.RecoveryProfile{ProfileID: "p1", Root: "/p", Device: 1, Inode: 2}
	computerRoot = port.RecoveryRoot{Path: "/p/computer", ProfileID: "p1", Device: 1, Inode: 3, OwnerUID: 501, Mode: 0700}
	chatRoot     = port.RecoveryRoot{Path: "/p/chat", ProfileID: "p1", Device: 1, Inode: 4, OwnerUID: 501, Mode: 0700}
	taskRoot     = port.RecoveryRoot{Path: "/p/task", ProfileID: "p1", Device: 1, Inode: 5, OwnerUID: 501, Mode: 0700}
	newChatRoot  = port.RecoveryRoot{Path: "/p/chat", ProfileID: "p1", Device: 1, Inode: 6, OwnerUID: 501, Mode: 0700}
	parentID     = port.JournalRoot{Device: 1, Inode: 2, OwnerUID: 501}
	chatID       = port.JournalRoot{Device: 1, Inode: 4, OwnerUID: 501}
	scope        = port.JournalScope{ProfileID: "p1", BackendGeneration: "current"}
	publication  = port.HandoffPublication{HandoffID: "handoff", ReceiptDigest: [32]byte{7}}
	digests      = [3][32]byte{{1}, {2}, {3}}
)

// input selects the consumed empty history the fakes observe: the planner
// port selects its plan, so the fakes need no canonical handoff record.
func input() port.PreservedRecoveryInput {
	return port.PreservedRecoveryInput{
		Profile:      profile,
		OwnerID:      "owner",
		ComputerID:   "computer",
		AccessDigest: [32]byte{9},
		Selection: port.PreservedRecoverySelection{
			OperationID:    "0123abcd-4567-89ab-cdef-0123456789ab",
			Current:        port.PreservedRecoveryBinding{Scope: scope, ParentRoot: parentID, ChatRoot: chatID},
			Next:           port.JournalScope{ProfileID: "p1", BackendGeneration: "next"},
			BuildID:        "build",
			HostLifetimeID: "host",
			ChildLaunchID:  "child",
			HandoffDigest:  digests[0], LifecycleDigest: digests[1], ResultsDigest: digests[2],
		},
	}
}

// observed is input with its digests zero, as an observation selects it.
func observed() port.PreservedRecoveryInput {
	in := input()
	in.Selection.HandoffDigest, in.Selection.LifecycleDigest, in.Selection.ResultsDigest = [32]byte{}, [32]byte{}, [32]byte{}
	return in
}

func (h *harness) service() *Service {
	return New(Dependencies{Profiles: h, Namespaces: h, Journals: h, Inventory: h, Archive: h, Stores: stores{h}, Retirement: h, Handoffs: h, Empty: h, Records: h, Computers: h, ValidID: func(id string) bool { return id != "" }, BuildID: "build", Now: time.Now})
}

func bounded(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	t.Cleanup(cancel)
	return ctx
}

// Profiles and the qualified profile.
func (h *harness) Valid(port.RecoveryProfile) bool { return h.fail["invalid profile"] == nil }
func (h *harness) ValidPath(string) bool           { return true }
func (h *harness) Qualify(port.RecoveryProfile) (port.QualifiedRecoveryProfile, error) {
	if err := h.record("qualify"); err != nil {
		return nil, err
	}
	return qualified{h}, nil
}

type qualified struct{ h *harness }

func (q qualified) Roots() (port.RecoveryRoot, port.RecoveryRoot, error) {
	return computerRoot, chatRoot, q.h.fail["roots"]
}
func (q qualified) TaskRoot() (port.RecoveryRoot, error) { return taskRoot, nil }
func (q qualified) Close() error                         { return q.h.record("profile close") }

// Namespaces and inventory.
func (h *harness) WithTask(_ context.Context, _ port.RecoveryRoot, visit func() error) error {
	if err := h.record("task"); err != nil {
		return err
	}
	err := visit()
	return errors.Join(err, h.record("task close"))
}
func (h *harness) Namespaces(_ context.Context, _, _, _ port.RecoveryRoot, steps int) error {
	if steps != 2 {
		return errors.New("steps")
	}
	return h.record("namespaces")
}
func (h *harness) Capture(_ context.Context, p port.RecoveryProfile, operationID string, chat port.RecoveryRoot) (port.PreservedSnapshot, error) {
	if p != profile || operationID != input().Selection.OperationID || chat != chatRoot {
		return nil, errors.New("capture input")
	}
	if err := h.record("capture inventory"); err != nil {
		return nil, err
	}
	return snapshot{h}, nil
}

type snapshot struct{ h *harness }

func (s snapshot) Verify(_ context.Context, preserved *port.RecoveryPreservation) error {
	if preserved != nil {
		return s.h.record("preserved inventory verify")
	}
	return s.h.record("inventory verify")
}

// Journals and their claims.
type claim struct {
	h    *harness
	name string
}

func (c claim) Verify() error { return c.h.record(c.name + " verify") }
func (c claim) Close() error  { return c.h.record(c.name + " close") }

type handoffClaim struct{ claim }

func (c handoffClaim) Observation() (port.PreservedHandoffObservation, error) {
	head := &port.HandoffHead{Record: &port.HandoffRecord{Consumption: &port.HandoffConsumption{NextBinding: port.HandoffBinding{ParentRoot: parentID, ChatRoot: chatID}}}}
	return port.PreservedHandoffObservation{Scope: scope, ParentRoot: parentID, ChatRoot: chatID, HeadDigest: digests[0], Steps: 2, EmptyHead: head}, nil
}

type lifecycleClaim struct{ claim }

func (c lifecycleClaim) Observation() (*port.PreservedLifecycleObservation, error) {
	if c.h.fail["no lifecycle"] != nil {
		return nil, nil
	}
	return &port.PreservedLifecycleObservation{Scope: scope, Root: chatID, SnapshotDigest: digests[1], Incarnations: []string{"current"}}, nil
}

type resultsClaim struct{ claim }

func (c resultsClaim) Observation() (port.PreservedResultsObservation, error) {
	return port.PreservedResultsObservation{Scope: scope, Root: chatID, StorageRoot: port.JournalRoot{Device: 1, Inode: 7, OwnerUID: 501}, SnapshotDigest: digests[2]}, c.h.fail["results observation"]
}

func (h *harness) Handoff(_ context.Context, p port.RecoveryProfile, chat port.RecoveryRoot, s port.JournalScope) (port.PreservedHandoffClaim, error) {
	if p != profile || chat != chatRoot || s != scope {
		return nil, errors.New("handoff input")
	}
	if err := h.record("handoff"); err != nil {
		return nil, err
	}
	return handoffClaim{claim{h, "handoff"}}, nil
}
func (h *harness) Lifecycle(_ context.Context, chat port.RecoveryRoot, s port.JournalScope) (port.PreservedLifecycleClaim, error) {
	if chat != chatRoot || s != scope {
		return nil, errors.New("lifecycle input")
	}
	if err := h.record("lifecycle"); err != nil {
		return nil, err
	}
	return lifecycleClaim{claim{h, "lifecycle"}}, nil
}
func (h *harness) Results(_ context.Context, chat port.RecoveryRoot, s port.JournalScope) (port.PreservedResultsClaim, error) {
	if chat != chatRoot || s != scope {
		return nil, errors.New("results input")
	}
	if err := h.record("results"); err != nil {
		return nil, err
	}
	return resultsClaim{claim{h, "results"}}, nil
}
func (h *harness) Inspect(_ context.Context, chat port.RecoveryRoot) (*port.RecoveryLifecycleInspection, error) {
	if chat != chatRoot {
		return nil, errors.New("inspect input")
	}
	return h.inspected, h.record("lifecycle inspect")
}

// Archive.
func (h *harness) Preserve(_ context.Context, in port.PreservedRecoveryInput, v port.PreservedRecoveryInspection, rechecks port.PreservedRechecks) (*port.RecoveryPreservation, error) {
	if !reflect.DeepEqual(in, input()) || v.Plan.Selection != in.Selection {
		return nil, errors.New("preserve input")
	}
	if err := h.record("preserve"); err != nil {
		return nil, err
	}
	rechecks.Started()
	if h.started != nil {
		return nil, h.started
	}
	if err := errors.Join(rechecks.Handoff(), rechecks.Lifecycle(), rechecks.Results(), rechecks.Original()); err != nil {
		return nil, err
	}
	return &port.RecoveryPreservation{NewChat: newChatRoot}, nil
}
func (h *harness) Verify(_ context.Context, p port.RecoveryProfile, computer, task port.RecoveryRoot, preserved *port.RecoveryPreservation) error {
	if p != profile || computer != computerRoot || task != taskRoot || preserved == nil || preserved.NewChat != newChatRoot {
		return errors.New("verify input")
	}
	return h.record("preserved verify")
}

// Stores and the fresh owners.
type closer struct {
	h    *harness
	name string
}

func (c closer) Close() error { return c.h.record(c.name + " close") }

type journal struct {
	port.Journal
	closer
}

type handoffStore struct {
	port.HandoffStore
	closer
}

func (s handoffStore) Fence(context.Context) error { return s.h.record("fence") }

func (h *harness) Journal(_ context.Context, chat port.RecoveryRoot) (port.RecoveryJournal, error) {
	if chat != newChatRoot {
		return nil, errors.New("journal input")
	}
	if err := h.record("journal"); err != nil {
		return nil, err
	}
	return journal{closer: closer{h, "journal"}}, nil
}

// stores is the harness as the store port, whose Results is the fresh store.
type stores struct{ *harness }

func (s stores) Results(_ context.Context, chat port.RecoveryRoot, next port.JournalScope) (interface{ Close() error }, error) {
	if chat != newChatRoot || next != input().Selection.Next {
		return nil, errors.New("results store input")
	}
	if err := s.record("results store"); err != nil {
		return nil, err
	}
	return closer{s.harness, "results store"}, nil
}

func (h *harness) Handoffs(_ context.Context, p port.RecoveryProfile, chat port.RecoveryRoot) (port.RecoveryHandoffStore, error) {
	if p != profile || chat != newChatRoot {
		return nil, errors.New("handoff store input")
	}
	if err := h.record("handoff store"); err != nil {
		return nil, err
	}
	return handoffStore{closer: closer{h, "handoff store"}}, nil
}
func (h *harness) Gate() port.Gate { return nil }
func (h *harness) Retire(_ context.Context, next port.JournalScope, _ port.Gate, _ port.Journal) (port.CleanRetirement, error) {
	if next != input().Selection.Next {
		return nil, errors.New("retire input")
	}
	return nil, h.record("retire")
}
func (h *harness) Open(port.HandoffStore) (port.RecoveryHandoff, error) { return owner{h}, nil }

type owner struct{ h *harness }

func (o owner) Capture(_ context.Context, b port.HandoffBinding, id string, _ port.CleanRetirement) (*port.HandoffPublication, error) {
	want := port.HandoffBinding{ProfileID: "p1", BackendGeneration: "next", BuildID: "build", HostLifetimeID: "host", ChildLaunchID: "child", ParentRoot: parentID, ChatRoot: port.JournalRoot{Device: 1, Inode: 6, OwnerUID: 501}}
	if b != want || id != input().Selection.OperationID {
		return nil, errors.New("capture input")
	}
	p := publication
	return &p, o.h.record("capture")
}
func (o owner) Acknowledge(_ context.Context, a port.HandoffACK) ([32]byte, error) {
	if a.Publication != publication {
		return [32]byte{}, errors.New("acknowledge input")
	}
	return [32]byte{9}, o.h.record("acknowledge")
}

// Planner and record rules.
func (h *harness) Select(s port.EmptyRecoverySelection, o port.EmptyRecoveryObservation, _ port.EmptyRecoveryRecordValidator) (*port.EmptyRecoveryPlan, error) {
	if s.HeadDigest != digests[0] || s.LifecycleDigest != digests[1] || o.Scope != scope || o.Root != chatID {
		return nil, errors.New("plan input")
	}
	return &port.EmptyRecoveryPlan{ArchiveName: "chat-retired-x"}, h.record("plan")
}
func (h *harness) Validate(port.HandoffRecord) error { return nil }

// Computer peer: each inspection holds its claim across visit.
func (h *harness) InspectAccess(_ context.Context, root string, b port.ComputerAccessBinding, expected [32]byte, visit func(port.ComputerAccessInspection) error) error {
	if root != computerRoot.Path || b != (port.ComputerAccessBinding{ProfileID: "p1", OwnerID: "owner", ComputerID: "computer"}) || expected != input().AccessDigest {
		return errors.New("access input")
	}
	if err := h.record("access"); err != nil {
		return err
	}
	return errors.Join(visit(port.ComputerAccessInspection{Digest: expected}), h.record("access close"))
}
func (h *harness) InspectSettled(context.Context, port.ComputerRoot, port.ComputerSelection, []port.ComputerSettledRecord, func(port.ComputerSettledInspection) error) error {
	return h.record("settled")
}
func (h *harness) InspectInterrupted(context.Context, port.ComputerRoot, port.ComputerSelection, []port.ComputerSettledRecord, func(port.ComputerInterruptedInspection) error) error {
	return h.record("interrupted")
}
func (h *harness) InspectPreserved(context.Context, port.ComputerRoot, port.ComputerSelection, []port.ComputerPreservedRecord, string, func(port.ComputerPreservedInspection) error) error {
	return h.record("preserved")
}
func (h *harness) InspectClosedEmpty(_ context.Context, root port.ComputerRoot, visit func(port.ComputerEmptyInspection) error) error {
	if root != (port.ComputerRoot{Path: computerRoot.Path, Device: 1, Inode: 3, OwnerUID: 501}) {
		return errors.New("closed empty input")
	}
	if err := h.record("closed empty"); err != nil {
		return err
	}
	return errors.Join(visit(port.ComputerEmptyInspection{Root: root}), h.record("closed empty close"))
}
func (h *harness) InspectOwner(_ context.Context, root port.ComputerRoot, selection port.ComputerSelection, expected []port.ComputerOwnerRecord, visit func(port.ComputerOwnerInspection) error) error {
	if selection != (port.ComputerSelection{OwnerID: "owner", ProfileID: "p1", ComputerID: "computer"}) || len(expected) != 1 {
		return errors.New("owner input")
	}
	if err := h.record("owner"); err != nil {
		return err
	}
	return errors.Join(visit(port.ComputerOwnerInspection{Root: root}), h.record("owner close"))
}
func (h *harness) InspectEmpty(context.Context, port.ComputerRoot) (*port.ComputerEmptyInspection, error) {
	return nil, h.record("empty")
}

func sequence(events ...string) []string { return events }

func join(parts ...[]string) []string {
	var all []string
	for _, part := range parts {
		all = append(all, part...)
	}
	return all
}

// claimsOpen is the acquisition, the plan and the first recheck every
// preserved recovery shares, up to the Computer peer's mutation inspection.
var claimsOpen = sequence("qualify", "task", "access", "handoff", "lifecycle", "results", "capture inventory", "plan", "handoff verify", "lifecycle verify", "results verify", "inventory verify", "namespaces", "closed empty")

// claimsClose is the release order: the Computer peer, the Chat claims in
// reverse, access, Task and the qualified profile last.
var claimsClose = sequence("closed empty close", "results close", "lifecycle close", "handoff close", "access close", "task close", "profile close")

func recheck() []string {
	return sequence("handoff verify", "lifecycle verify", "results verify", "inventory verify", "namespaces")
}

func requireEvents(t *testing.T, h *harness, want []string) {
	t.Helper()
	if !reflect.DeepEqual(h.events, want) {
		t.Fatalf("events\n got %s\nwant %s", strings.Join(h.events, ", "), strings.Join(want, ", "))
	}
}

func TestInspectHoldsEveryClaimAcrossTwoRechecksThroughThePeer(t *testing.T) {
	h := &harness{}
	var seen []port.PreservedRecoveryInspection
	result, err := h.service().Inspect(bounded(t), InspectQuery{Input: input(), Visit: func(v port.PreservedRecoveryInspection) error {
		h.record("visit")
		seen = append(seen, v)
		return nil
	}})
	if err != nil || result == nil || len(seen) != 1 {
		t.Fatalf("Inspect = %v, %v after %d visits", result, err, len(seen))
	}
	requireEvents(t, h, join(claimsOpen, recheck(), sequence("visit"), recheck(), claimsClose))
	v := seen[0]
	if v.Computer != computerRoot || v.Chat != chatRoot || v.Task != taskRoot || v.Handoff.Steps != 2 || v.Plan.Selection != input().Selection || v.Plan.ArchiveName != "chat-retired-x" || v.EmptyMutations == nil || v.Mutations != nil || v.Access.Digest != input().AccessDigest || v.Lifecycle.SnapshotDigest != digests[1] || v.Results.SnapshotDigest != digests[2] {
		t.Fatalf("observation = %+v", v)
	}
}

func TestInspectSelectsTheOwnerInspectionForMutations(t *testing.T) {
	h := &harness{}
	in := input()
	in.Mutations = []port.ComputerOwnerRecord{{Key: "k"}}
	var seen *port.ComputerOwnerInspection
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: in, Visit: func(v port.PreservedRecoveryInspection) error { seen = v.Mutations; return nil }}); err != nil || seen == nil {
		t.Fatal(err)
	}
	open := append(append([]string(nil), claimsOpen[:len(claimsOpen)-1]...), "owner")
	closing := append([]string{"owner close"}, claimsClose[1:]...)
	requireEvents(t, h, join(open, recheck(), recheck(), closing))
}

func TestInspectReturnsTheVisitorErrorAfterItsFinalRecheck(t *testing.T) {
	h := &harness{}
	failure := errors.New("visitor")
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: input(), Visit: func(port.PreservedRecoveryInspection) error { return failure }}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	requireEvents(t, h, join(claimsOpen, recheck(), recheck(), claimsClose))
}

func TestInspectRefusesBeforeAnyEffect(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		edit func(*port.PreservedRecoveryInput, *harness)
	}{
		"unbounded": {context.Background(), func(*port.PreservedRecoveryInput, *harness) {}},
		"cancelled": {cancelled, func(*port.PreservedRecoveryInput, *harness) {}},
		"invalid profile": {nil, func(_ *port.PreservedRecoveryInput, h *harness) {
			h.fail = map[string]error{"invalid profile": archive.Refused}
		}},
		"owner identifier":    {nil, func(in *port.PreservedRecoveryInput, _ *harness) { in.OwnerID = "" }},
		"computer identifier": {nil, func(in *port.PreservedRecoveryInput, _ *harness) { in.ComputerID = "" }},
		"other build":         {nil, func(in *port.PreservedRecoveryInput, _ *harness) { in.Selection.BuildID = "other" }},
		"other profile":       {nil, func(in *port.PreservedRecoveryInput, _ *harness) { in.Selection.Current.Scope.ProfileID = "p2" }},
		"no generation":       {nil, func(in *port.PreservedRecoveryInput, _ *harness) { in.Selection.Current.Scope.BackendGeneration = "" }},
		"129 owner mutations": {nil, func(in *port.PreservedRecoveryInput, _ *harness) {
			in.Mutations = make([]port.ComputerOwnerRecord, 129)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			h := &harness{}
			in := input()
			c.edit(&in, h)
			ctx := c.ctx
			if ctx == nil {
				ctx = bounded(t)
			}
			if result, err := h.service().Inspect(ctx, InspectQuery{Input: in, Visit: func(port.PreservedRecoveryInspection) error { t.Fatal("visited"); return nil }}); err != archive.Refused || result != nil {
				t.Fatalf("Inspect = %v, %v", result, err)
			}
			requireEvents(t, h, nil)
		})
	}
	h := &harness{}
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: input()}); err != archive.Refused || len(h.events) != 0 {
		t.Fatalf("nil visitor = %v after %v", err, h.events)
	}
	in := input()
	in.Mutations = make([]port.ComputerOwnerRecord, 128)
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: in, Visit: func(port.PreservedRecoveryInspection) error { return nil }}); err == archive.Refused || len(h.events) == 0 {
		t.Fatalf("128 owner mutations = %v after %v", err, h.events)
	}
}

func TestInspectRefusesAnotherChatOrParentAfterQualification(t *testing.T) {
	for name, edit := range map[string]func(*port.PreservedRecoveryInput){
		"chat":   func(in *port.PreservedRecoveryInput) { in.Selection.Current.ChatRoot.Inode = 9 },
		"parent": func(in *port.PreservedRecoveryInput) { in.Selection.Current.ParentRoot.Inode = 9 },
	} {
		h := &harness{}
		in := input()
		edit(&in)
		if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: in, Visit: func(port.PreservedRecoveryInspection) error { return nil }}); !errors.Is(err, archive.Refused) || err.Error() != string(archive.Refused) {
			t.Fatal(name, err)
		}
		requireEvents(t, h, sequence("qualify", "profile close"))
	}
}

func TestInspectRefusesAMissingLifecycleOrAnotherScope(t *testing.T) {
	h := &harness{fail: map[string]error{"no lifecycle": errors.New("set")}}
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: input(), Visit: func(port.PreservedRecoveryInspection) error { return nil }}); !errors.Is(err, archive.Refused) {
		t.Fatal(err)
	}
	requireEvents(t, h, sequence("qualify", "task", "access", "handoff", "lifecycle", "results", "results close", "lifecycle close", "handoff close", "access close", "task close", "profile close"))
}

func TestInspectJoinsEveryCloseErrorInReverseOrder(t *testing.T) {
	lifecycle, access, profileClose := errors.New("lifecycle close"), errors.New("access close"), errors.New("profile close")
	h := &harness{fail: map[string]error{"lifecycle close": lifecycle, "access close": access, "profile close": profileClose}}
	_, err := h.service().Inspect(bounded(t), InspectQuery{Input: input(), Visit: func(port.PreservedRecoveryInspection) error { return nil }})
	if got := err.Error(); got != "lifecycle close\naccess close\nprofile close" || !errors.Is(err, lifecycle) || !errors.Is(err, access) || !errors.Is(err, profileClose) {
		t.Fatalf("error = %q", got)
	}
}

func TestInspectStopsAtTheFirstFailedRecheck(t *testing.T) {
	// The original claims and inventory are rechecked together; the first
	// failed recheck stops before the namespaces.
	for step, last := range map[string]string{"inventory verify": "inventory verify", "namespaces": "namespaces", "handoff verify": "inventory verify"} {
		failure := errors.New(step)
		h := &harness{fail: map[string]error{step: failure}}
		_, err := h.service().Inspect(bounded(t), InspectQuery{Input: input(), Visit: func(port.PreservedRecoveryInspection) error { t.Fatal("visited"); return nil }})
		if !errors.Is(err, failure) {
			t.Fatal(step, err)
		}
		at := 0
		for at < len(claimsOpen) && claimsOpen[at] != last {
			at++
		}
		requireEvents(t, h, join(claimsOpen[:at+1], sequence("results close", "lifecycle close", "handoff close", "access close", "task close", "profile close")))
	}
}

func TestObserveSelectsTheObservedDigests(t *testing.T) {
	h := &harness{}
	var seen []port.PreservedRecoveryInspection
	result, err := h.service().Observe(bounded(t), ObserveQuery{Input: observed(), Visit: func(v port.PreservedRecoveryInspection) error { seen = append(seen, v); return nil }})
	if err != nil || result == nil || len(seen) != 1 || seen[0].Plan.Selection != input().Selection {
		t.Fatalf("Observe = %v, %v, %+v", result, err, seen)
	}
	requireEvents(t, h, join(claimsOpen, recheck(), recheck(), claimsClose))
}

func TestObserveRefusesSelectedDigestsBeforeAnyEffect(t *testing.T) {
	for n := range digests {
		h := &harness{}
		in := observed()
		[]*[32]byte{&in.Selection.HandoffDigest, &in.Selection.LifecycleDigest, &in.Selection.ResultsDigest}[n][0] = 1
		if result, err := h.service().Observe(bounded(t), ObserveQuery{Input: in, Visit: func(port.PreservedRecoveryInspection) error { return nil }}); err != archive.Refused || result != nil || len(h.events) != 0 {
			t.Fatalf("digest %d: %v, %v after %v", n, result, err, h.events)
		}
	}
	h := &harness{}
	if _, err := h.service().Observe(bounded(t), ObserveQuery{Input: observed()}); err != archive.Refused || len(h.events) != 0 {
		t.Fatalf("nil visitor = %v", err)
	}
	// A selection whose digests the observation does not match is no plan.
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: observed(), Visit: func(port.PreservedRecoveryInspection) error { return nil }}); !errors.Is(err, archive.Refused) {
		t.Fatal(err)
	}
}

func TestHandoffCodesAreTheDomainCodes(t *testing.T) {
	if handoff.Unknown.Error() != "CHAT_HANDOFF_UNKNOWN" || archive.Refused.Error() != "CHAT_PRESERVED_RECOVERY_REFUSED" {
		t.Fatal("codes changed")
	}
}
