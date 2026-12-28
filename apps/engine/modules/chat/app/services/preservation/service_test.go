package preservation

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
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
	inspected *recovery.LifecycleInspection
	// started is the preservation's failure after its first effect began.
	started error
}

func (h *harness) record(event string) error {
	h.events = append(h.events, event)
	return h.fail[event]
}

var (
	devRoot      = "/private/tmp/Farol Dev/farol-state/go-core"
	profile      = recovery.RecoveryProfile{ProfileID: "p1", Root: devRoot, Device: 1, Inode: 2}
	computerRoot = recovery.RecoveryRoot{Path: devRoot + "/computer", ProfileID: "p1", Device: 1, Inode: 3, OwnerUID: 501, Mode: 0700}
	chatRoot     = recovery.RecoveryRoot{Path: devRoot + "/chat", ProfileID: "p1", Device: 1, Inode: 4, OwnerUID: 501, Mode: 0700}
	taskRoot     = recovery.RecoveryRoot{Path: devRoot + "/task", ProfileID: "p1", Device: 1, Inode: 5, OwnerUID: 501, Mode: 0700}
	newChatRoot  = recovery.RecoveryRoot{Path: devRoot + "/chat", ProfileID: "p1", Device: 1, Inode: 6, OwnerUID: 501, Mode: 0700}
	parentID     = domainjournal.Root{Device: 1, Inode: 2, OwnerUID: 501}
	chatID       = domainjournal.Root{Device: 1, Inode: 4, OwnerUID: 501}
	scope        = domainjournal.Scope{ProfileID: "p1", BackendGeneration: "current"}
	publication  = handoff.Publication{HandoffID: "handoff", ReceiptDigest: [32]byte{7}}
	digests      = [3][32]byte{{1}, {2}, {3}}
)

// input selects the consumed empty history the fakes observe: the planner
// port selects its plan, so the fakes need no canonical handoff record.
func input() recovery.PreservedRecoveryInput {
	return recovery.PreservedRecoveryInput{
		Profile:      profile,
		OwnerID:      "owner",
		ComputerID:   "computer",
		AccessDigest: [32]byte{9},
		Selection: recovery.PreservedRecoverySelection{
			OperationID:    "0123abcd-4567-89ab-cdef-0123456789ab",
			Current:        recovery.PreservedRecoveryBinding{Scope: scope, ParentRoot: parentID, ChatRoot: chatID},
			Next:           domainjournal.Scope{ProfileID: "p1", BackendGeneration: "next"},
			BuildID:        "build",
			HostLifetimeID: "host",
			ChildLaunchID:  "child",
			HandoffDigest:  digests[0], LifecycleDigest: digests[1], ResultsDigest: digests[2],
		},
	}
}

// observed is input with its digests zero, as an observation selects it.
func observed() recovery.PreservedRecoveryInput {
	in := input()
	in.Selection.HandoffDigest, in.Selection.LifecycleDigest, in.Selection.ResultsDigest = [32]byte{}, [32]byte{}, [32]byte{}
	return in
}

func (h *harness) service() *Service {
	return New(Dependencies{Profiles: h, Namespaces: h, Journals: h, Inventory: h, Archive: h, Stores: stores{h}, Retirement: h, Handoffs: h, Empty: h, Records: h, Policy: archive.New(), Computers: h, ValidID: func(id string) bool { return id != "" }, BuildID: "build", Now: time.Now})
}

func bounded(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	t.Cleanup(cancel)
	return ctx
}

// Profiles and the qualified profile.
func (h *harness) Valid(recovery.RecoveryProfile) bool { return h.fail["invalid profile"] == nil }
func (h *harness) ValidPath(string) bool               { return true }
func (h *harness) Qualify(recovery.RecoveryProfile) (client.QualifiedRecoveryProfile, error) {
	if err := h.record("qualify"); err != nil {
		return nil, err
	}
	return qualified{h}, nil
}

type qualified struct{ h *harness }

func (q qualified) Roots() (recovery.RecoveryRoot, recovery.RecoveryRoot, error) {
	return computerRoot, chatRoot, q.h.fail["roots"]
}
func (q qualified) TaskRoot() (recovery.RecoveryRoot, error) { return taskRoot, nil }
func (q qualified) Close() error                             { return q.h.record("profile close") }

// Namespaces and inventory.
func (h *harness) WithTask(_ context.Context, _ recovery.RecoveryRoot, visit func() error) error {
	if err := h.record("task"); err != nil {
		return err
	}
	err := visit()
	return errors.Join(err, h.record("task close"))
}
func (h *harness) Namespaces(_ context.Context, _, _, _ recovery.RecoveryRoot, steps int) error {
	if steps != 2 {
		return errors.New("steps")
	}
	return h.record("namespaces")
}
func (h *harness) Capture(_ context.Context, p recovery.RecoveryProfile, operationID string, chat recovery.RecoveryRoot) (store.PreservedSnapshot, error) {
	if p != profile || operationID != input().Selection.OperationID || chat != chatRoot {
		return nil, errors.New("capture input")
	}
	if err := h.record("capture inventory"); err != nil {
		return nil, err
	}
	return snapshot{h}, nil
}

type snapshot struct{ h *harness }

func (s snapshot) Verify(_ context.Context, preserved *store.RecoveryPreservation) error {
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

func (c handoffClaim) Observation() (recovery.PreservedHandoffObservation, error) {
	head := &handoff.Head{Record: &handoff.Record{Consumption: &handoff.Consumption{NextBinding: handoff.Binding{ParentRoot: parentID, ChatRoot: chatID}}}}
	return recovery.PreservedHandoffObservation{Scope: scope, ParentRoot: parentID, ChatRoot: chatID, HeadDigest: digests[0], Steps: 2, EmptyHead: head}, nil
}

type lifecycleClaim struct{ claim }

func (c lifecycleClaim) Observation() (*recovery.PreservedLifecycleObservation, error) {
	if c.h.fail["no lifecycle"] != nil {
		return nil, nil
	}
	return &recovery.PreservedLifecycleObservation{Scope: scope, Root: chatID, SnapshotDigest: digests[1], Incarnations: []string{"current"}}, nil
}

type resultsClaim struct{ claim }

func (c resultsClaim) Observation() (recovery.PreservedResultsObservation, error) {
	return recovery.PreservedResultsObservation{Scope: scope, Root: chatID, StorageRoot: domainjournal.Root{Device: 1, Inode: 7, OwnerUID: 501}, SnapshotDigest: digests[2]}, c.h.fail["results observation"]
}

func (h *harness) Handoff(_ context.Context, p recovery.RecoveryProfile, chat recovery.RecoveryRoot, s domainjournal.Scope) (repo.PreservedHandoffClaim, error) {
	if p != profile || chat != chatRoot || s != scope {
		return nil, errors.New("handoff input")
	}
	if err := h.record("handoff"); err != nil {
		return nil, err
	}
	return handoffClaim{claim{h, "handoff"}}, nil
}
func (h *harness) Lifecycle(_ context.Context, chat recovery.RecoveryRoot, s domainjournal.Scope) (repo.PreservedLifecycleClaim, error) {
	if chat != chatRoot || s != scope {
		return nil, errors.New("lifecycle input")
	}
	if err := h.record("lifecycle"); err != nil {
		return nil, err
	}
	return lifecycleClaim{claim{h, "lifecycle"}}, nil
}
func (h *harness) Results(_ context.Context, chat recovery.RecoveryRoot, s domainjournal.Scope) (repo.PreservedResultsClaim, error) {
	if chat != chatRoot || s != scope {
		return nil, errors.New("results input")
	}
	if err := h.record("results"); err != nil {
		return nil, err
	}
	return resultsClaim{claim{h, "results"}}, nil
}
func (h *harness) Inspect(_ context.Context, chat recovery.RecoveryRoot) (*recovery.LifecycleInspection, error) {
	if chat != chatRoot {
		return nil, errors.New("inspect input")
	}
	return h.inspected, h.record("lifecycle inspect")
}

// Archive.
func (h *harness) Preserve(_ context.Context, in recovery.PreservedRecoveryInput, v recovery.PreservedRecoveryInspection, rechecks store.PreservedRechecks) (*store.RecoveryPreservation, error) {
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
	return &store.RecoveryPreservation{NewChat: newChatRoot}, nil
}
func (h *harness) Verify(_ context.Context, p recovery.RecoveryProfile, computer, task recovery.RecoveryRoot, preserved *store.RecoveryPreservation) error {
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
	repo.Journal
	closer
}

type handoffStore struct {
	repo.HandoffStore
	closer
}

func (s handoffStore) Fence(context.Context) error { return s.h.record("fence") }

func (h *harness) Journal(_ context.Context, chat recovery.RecoveryRoot) (repo.RecoveryJournal, error) {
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

func (s stores) Results(_ context.Context, chat recovery.RecoveryRoot, next domainjournal.Scope) (interface{ Close() error }, error) {
	if chat != newChatRoot || next != input().Selection.Next {
		return nil, errors.New("results store input")
	}
	if err := s.record("results store"); err != nil {
		return nil, err
	}
	return closer{s.harness, "results store"}, nil
}

func (h *harness) Handoffs(_ context.Context, p recovery.RecoveryProfile, chat recovery.RecoveryRoot) (repo.RecoveryHandoffStore, error) {
	if p != profile || chat != newChatRoot {
		return nil, errors.New("handoff store input")
	}
	if err := h.record("handoff store"); err != nil {
		return nil, err
	}
	return handoffStore{closer: closer{h, "handoff store"}}, nil
}
func (h *harness) Gate() domainowner.Gate { return nil }
func (h *harness) Retire(_ context.Context, next domainjournal.Scope, _ domainowner.Gate, _ repo.Journal) (repo.CleanRetirement, error) {
	if next != input().Selection.Next {
		return nil, errors.New("retire input")
	}
	return nil, h.record("retire")
}
func (h *harness) Open(repo.HandoffStore) (capability.RecoveryHandoff, error) { return owner{h}, nil }

type owner struct{ h *harness }

func (o owner) Capture(_ context.Context, b handoff.Binding, id string, _ repo.CleanRetirement) (*handoff.Publication, error) {
	want := handoff.Binding{ProfileID: "p1", BackendGeneration: "next", BuildID: "build", HostLifetimeID: "host", ChildLaunchID: "child", ParentRoot: parentID, ChatRoot: domainjournal.Root{Device: 1, Inode: 6, OwnerUID: 501}}
	if b != want || id != input().Selection.OperationID {
		return nil, errors.New("capture input")
	}
	p := publication
	return &p, o.h.record("capture")
}
func (o owner) Acknowledge(_ context.Context, a handoff.ACK) ([32]byte, error) {
	if a.Publication != publication {
		return [32]byte{}, errors.New("acknowledge input")
	}
	return [32]byte{9}, o.h.record("acknowledge")
}

// Planner and record rules.
func (h *harness) Select(s recovery.EmptyRecoverySelection, o capability.EmptyRecoveryObservation, _ capability.EmptyRecoveryRecordValidator) (*recovery.EmptyRecoveryPlan, error) {
	if s.HeadDigest != digests[0] || s.LifecycleDigest != digests[1] || o.Scope != scope || o.Root != chatID {
		return nil, errors.New("plan input")
	}
	return &recovery.EmptyRecoveryPlan{ArchiveName: "chat-retired-x"}, h.record("plan")
}
func (h *harness) Validate(handoff.Record) error { return nil }

// Computer peer: each inspection holds its claim across visit.
func (h *harness) InspectAccess(_ context.Context, root string, b recovery.ComputerAccessBinding, expected [32]byte, visit func(recovery.ComputerAccessInspection) error) error {
	if root != computerRoot.Path || b != (recovery.ComputerAccessBinding{ProfileID: "p1", OwnerID: "owner", ComputerID: "computer"}) || expected != input().AccessDigest {
		return errors.New("access input")
	}
	if err := h.record("access"); err != nil {
		return err
	}
	return errors.Join(visit(recovery.ComputerAccessInspection{Digest: expected}), h.record("access close"))
}
func (h *harness) InspectSettled(context.Context, recovery.ComputerRoot, peer.ComputerSelection, []recovery.ComputerSettledRecord, func(recovery.ComputerSettledInspection) error) error {
	return h.record("settled")
}
func (h *harness) InspectInterrupted(context.Context, recovery.ComputerRoot, peer.ComputerSelection, []recovery.ComputerSettledRecord, func(recovery.ComputerInterruptedInspection) error) error {
	return h.record("interrupted")
}
func (h *harness) InspectPreserved(context.Context, recovery.ComputerRoot, peer.ComputerSelection, []recovery.ComputerPreservedRecord, string, func(recovery.ComputerPreservedInspection) error) error {
	return h.record("preserved")
}
func (h *harness) InspectClosedEmpty(_ context.Context, root recovery.ComputerRoot, visit func(recovery.ComputerEmptyInspection) error) error {
	if root != (recovery.ComputerRoot{Path: computerRoot.Path, Device: 1, Inode: 3, OwnerUID: 501}) {
		return errors.New("closed empty input")
	}
	if err := h.record("closed empty"); err != nil {
		return err
	}
	return errors.Join(visit(recovery.ComputerEmptyInspection{Root: root}), h.record("closed empty close"))
}
func (h *harness) InspectOwner(_ context.Context, root recovery.ComputerRoot, selection peer.ComputerSelection, expected []recovery.ComputerOwnerRecord, visit func(recovery.ComputerOwnerInspection) error) error {
	if selection != (peer.ComputerSelection{OwnerID: "owner", ProfileID: "p1", ComputerID: "computer"}) || len(expected) != 1 {
		return errors.New("owner input")
	}
	if err := h.record("owner"); err != nil {
		return err
	}
	return errors.Join(visit(recovery.ComputerOwnerInspection{Root: root}), h.record("owner close"))
}
func (h *harness) InspectEmpty(context.Context, recovery.ComputerRoot) (*recovery.ComputerEmptyInspection, error) {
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

// Only a Dev profile is maintained here: an installed root, or any root
// outside the Dev namespace, is refused before any port is reached, so it is
// never qualified, inspected or archived.
func TestEveryOperationRefusesAProfileOutsideTheDevNamespace(t *testing.T) {
	refusing := true
	visit := func(recovery.PreservedRecoveryInspection) error {
		if refusing {
			t.Fatal("a refused root reached the visitor")
		}
		return nil
	}
	host := func(p handoff.Publication) (handoff.Publication, error) {
		if refusing {
			t.Fatal("a refused root reached the host")
		}
		return p, nil
	}
	operations := map[string]func(*Service, recovery.PreservedRecoveryInput) error{
		"inspect": func(s *Service, in recovery.PreservedRecoveryInput) error {
			_, err := s.Inspect(bounded(t), InspectQuery{Input: in, Visit: visit})
			return err
		},
		"observe": func(s *Service, in recovery.PreservedRecoveryInput) error {
			in.Selection.HandoffDigest, in.Selection.LifecycleDigest, in.Selection.ResultsDigest = [32]byte{}, [32]byte{}, [32]byte{}
			_, err := s.Observe(bounded(t), ObserveQuery{Input: in, Visit: visit})
			return err
		},
		"discover": func(s *Service, in recovery.PreservedRecoveryInput) error {
			d := discovery()
			d.Profile = in.Profile
			_, err := s.Discover(bounded(t), DiscoverQuery{Input: d, Visit: visit})
			return err
		},
		"preserve": func(s *Service, in recovery.PreservedRecoveryInput) error {
			_, err := s.Preserve(bounded(t), PreserveCommand{Input: in, Host: host})
			return err
		},
	}
	for _, root := range []string{"/private/tmp/io.github.legrch.farol/farol-state/go-core", "/private/tmp/Farol/farol-state/go-core", "/private/tmp/Farol Dev/farol-state/other"} {
		for name, run := range operations {
			h := &harness{}
			in := input()
			in.Profile.Root = root
			if err := run(h.service(), in); !errors.Is(err, recovery.Refused) || err.Error() != recovery.Refused.Error() || len(h.events) != 0 {
				t.Errorf("%s at %s: %v after %v", name, root, err, h.events)
			}
		}
	}
	// The same selections at the Dev root reach their ports.
	refusing = false
	for name, run := range operations {
		h := &harness{}
		snapshotOf(h)
		if err := run(h.service(), input()); len(h.events) == 0 {
			t.Errorf("%s at the Dev root reached no port: %v", name, err)
		}
	}
}

func TestHandoffCodesAreTheDomainCodes(t *testing.T) {
	if handoff.Unknown.Error() != "CHAT_HANDOFF_UNKNOWN" || recovery.Refused.Error() != "CHAT_PRESERVED_RECOVERY_REFUSED" {
		t.Fatal("codes changed")
	}
}
