package recovery

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/native/recovery"
)

// harness fakes every recovery port and records each effect in order, so a
// test pins the exact acquisition, recheck, effect and close sequence.
type harness struct {
	// The real digests, over the controlled archive.
	recoverynative.Digests
	events []string
	fail   map[string]error
	// prepared qualifies the profile after preparation, with its new Chat.
	prepared bool
}

func (h *harness) record(event string) error {
	h.events = append(h.events, event)
	return h.fail[event]
}

var (
	computerRoot = recovery.RecoveryRoot{Path: "/p/computer", ProfileID: "p1", Device: 1, Inode: 3, OwnerUID: 501, Mode: 0700}
	chatRoot     = recovery.RecoveryRoot{Path: "/p/chat", ProfileID: "p1", Device: 1, Inode: 4, OwnerUID: 501, Mode: 0700}
	taskRoot     = recovery.RecoveryRoot{Path: "/p/task", ProfileID: "p1", Device: 1, Inode: 5, OwnerUID: 501, Mode: 0700}
	newChatRoot  = recovery.RecoveryRoot{Path: "/p/chat", ProfileID: "p1", Device: 1, Inode: 6, OwnerUID: 501, Mode: 0700}
	publication  = handoff.Publication{HandoffID: "handoff", ReceiptDigest: [32]byte{7}}
)

// The interrupted selection pins these digests; the observed head and lifecycle
// below answer it, so the real rule selects the plan.
var (
	headDigest      = [32]byte{3}
	lifecycleDigest = [32]byte{4}
)

func chatIdentity() domainjournal.Root {
	return domainjournal.Root{Device: 1, Inode: 4, OwnerUID: 501}
}

func originalBinding() handoff.Binding {
	return handoff.Binding{ProfileID: "p1", BackendGeneration: "original", BuildID: "old-build", HostLifetimeID: "original-host", ChildLaunchID: "original-child", ParentRoot: domainjournal.Root{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: chatIdentity()}
}

func retirement() domainjournal.RetirementWrite {
	return domainjournal.RetirementWrite{Scope: domainjournal.Scope{ProfileID: "p1", BackendGeneration: "original"}, Root: chatIdentity(), Revision: 1, Turns: []domainjournal.RetirementTurn{}}
}

// input is an ordinary interrupted selection.
func input() recovery.EmptyRecoveryInput {
	return recovery.EmptyRecoveryInput{
		Profile:     recovery.RecoveryProfile{ProfileID: "p1", Root: "/p", Device: 1, Inode: 2},
		OwnerID:     "owner",
		ComputerID:  "computer",
		Interrupted: &recovery.InterruptedRecovery{OriginalHandoffID: "original-handoff", ExpectedACKDigest: headDigest},
		Selection: recovery.EmptyRecoverySelection{
			OperationID:     "0123abcd-4567-89ab-cdef-0123456789ab",
			BuildID:         "build",
			Current:         originalBinding(),
			HeadDigest:      headDigest,
			LifecycleDigest: lifecycleDigest,
			Next:            domainjournal.Scope{ProfileID: "p1", BackendGeneration: "next"},
			HostLifetimeID:  "fresh-host",
			ChildLaunchID:   "fresh-child",
		},
	}
}

func (h *harness) service() *Service {
	return New(Dependencies{Profiles: h, Namespaces: h, Journals: h, Archive: h, Stores: stores{h}, Retirement: h, Handoffs: h, Records: h, Computers: h, ValidID: func(id string) bool { return id != "" }, BuildID: "build"})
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
	if q.h.prepared {
		return computerRoot, newChatRoot, nil
	}
	return computerRoot, chatRoot, nil
}
func (q qualified) TaskRoot() (recovery.RecoveryRoot, error) { return taskRoot, nil }
func (q qualified) Close() error                             { return q.h.record("profile close") }

// Namespaces.
func (h *harness) WithTask(_ context.Context, _ recovery.RecoveryRoot, visit func() error) error {
	if err := h.record("task"); err != nil {
		return err
	}
	err := visit()
	return errors.Join(err, h.record("task close"))
}
func (h *harness) Namespaces(context.Context, recovery.RecoveryRoot, recovery.RecoveryRoot, recovery.RecoveryRoot, int) error {
	return h.record("namespaces")
}

// Journals and their claims.
type claim struct {
	h    *harness
	name string
}

func (c claim) Verify() error { return c.h.record(c.name + " verify") }
func (c claim) Close() error  { return c.h.record(c.name + " close") }
func (c claim) handoff() (repo.RecoveryHandoffObservation, error) {
	p := handoff.Publication{Binding: originalBinding(), HandoffID: "original-handoff", ReceiptDigest: lifecycleDigest}
	r := handoff.Record{Version: 1, Stage: handoff.Acknowledged, Origin: handoff.LiveOwner, Publication: p, Receipt: domainjournal.RetirementReceipt{Write: retirement(), PublicationDigest: lifecycleDigest}, ACK: &handoff.ACK{Publication: p}}
	return repo.RecoveryHandoffObservation{Head: &handoff.Head{Record: &r, Digest: headDigest, EmptyRetirementChain: true}, Steps: 2}, nil
}

type handoffClaim struct{ claim }

func (c handoffClaim) Observation() (repo.RecoveryHandoffObservation, error) { return c.handoff() }

type lifecycleClaim struct{ claim }

func (c lifecycleClaim) Observation() (repo.RecoveryLifecycleObservation, error) {
	w := retirement()
	return repo.RecoveryLifecycleObservation{Scope: w.Scope, Root: w.Root, SnapshotDigest: lifecycleDigest, Incarnations: []string{w.Scope.BackendGeneration}, Retirement: &w}, nil
}

type resultsClaim struct{ claim }

func (c resultsClaim) Observation() (repo.RecoveryResultsObservation, error) {
	return repo.RecoveryResultsObservation{Root: chatIdentity(), StorageRoot: domainjournal.Root{Device: 1, Inode: 7, OwnerUID: 501}}, c.h.fail["results observation"]
}

type acknowledgedClaim struct{ claim }

func (c acknowledgedClaim) Observation() *handoff.Head { return nil }

func (h *harness) Handoff(context.Context, recovery.RecoveryProfile, recovery.RecoveryRoot, domainjournal.Scope, bool) (repo.RecoveryHandoffClaim, error) {
	if err := h.record("handoff"); err != nil {
		return nil, err
	}
	return handoffClaim{claim{h, "handoff"}}, nil
}
func (h *harness) Lifecycle(context.Context, recovery.RecoveryRoot, domainjournal.Scope, bool) (repo.RecoveryLifecycleClaim, error) {
	if err := h.record("lifecycle"); err != nil {
		return nil, err
	}
	return lifecycleClaim{claim{h, "lifecycle"}}, nil
}
func (h *harness) Results(context.Context, recovery.RecoveryRoot, domainjournal.Scope) (repo.RecoveryResultsClaim, error) {
	if err := h.record("results"); err != nil {
		return nil, err
	}
	return resultsClaim{claim{h, "results"}}, nil
}
func (h *harness) Acknowledged(context.Context, recovery.RecoveryProfile, recovery.RecoveryRoot, handoff.Binding, string) (repo.RecoveryAcknowledgedClaim, error) {
	if err := h.record("acknowledged"); err != nil {
		return nil, err
	}
	return acknowledgedClaim{claim{h, "acknowledged"}}, nil
}
func (h *harness) Inspect(context.Context, recovery.RecoveryRoot) (*recovery.LifecycleInspection, error) {
	return nil, h.record("lifecycle inspect")
}

// Archive.
func (h *harness) Preserve(_ context.Context, _ recovery.EmptyRecoveryInput, _ recovery.EmptyRecoveryInspection, rechecks store.RecoveryRechecks) (*store.RecoveryPreservation, error) {
	if err := h.record("preserve"); err != nil {
		return nil, err
	}
	if err := errors.Join(rechecks.Handoff(), rechecks.Lifecycle(), rechecks.Results()); err != nil {
		return nil, err
	}
	return &store.RecoveryPreservation{NewChat: newChatRoot}, nil
}
func (h *harness) Verify(context.Context, recovery.RecoveryProfile, recovery.RecoveryRoot, recovery.RecoveryRoot, *store.RecoveryPreservation) error {
	return h.record("preserved verify")
}
func (h *harness) Pending(recovery.PreparedEmptyInput) (store.RecoveryFile, error) {
	return store.RecoveryFile{}, h.record("pending")
}
func (h *harness) Archived(context.Context, recovery.PreparedEmptyInput) (map[string]store.RecoveryFile, error) {
	return map[string]store.RecoveryFile{}, h.record("archived")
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

func (h *harness) Journal(context.Context, recovery.RecoveryRoot) (repo.RecoveryJournal, error) {
	if err := h.record("journal"); err != nil {
		return nil, err
	}
	return journal{closer: closer{h, "journal"}}, nil
}

// stores is the harness as the store port, whose Results is the fresh store.
type stores struct{ *harness }

func (s stores) Results(context.Context, recovery.RecoveryRoot, domainjournal.Scope) (interface{ Close() error }, error) {
	if err := s.record("results store"); err != nil {
		return nil, err
	}
	return closer{s.harness, "results store"}, nil
}

func (h *harness) Handoffs(context.Context, recovery.RecoveryProfile, recovery.RecoveryRoot) (repo.RecoveryHandoffStore, error) {
	if err := h.record("handoff store"); err != nil {
		return nil, err
	}
	return handoffStore{closer: closer{h, "handoff store"}}, nil
}
func (h *harness) Gate() domainowner.Gate { return nil }
func (h *harness) Retire(context.Context, domainjournal.Scope, domainowner.Gate, repo.Journal) (repo.CleanRetirement, error) {
	return nil, h.record("retire")
}
func (h *harness) Open(repo.HandoffStore) (capability.RecoveryHandoff, error) { return owner{h}, nil }

type owner struct{ h *harness }

func (o owner) Capture(context.Context, handoff.Binding, string, repo.CleanRetirement) (*handoff.Publication, error) {
	p := publication
	return &p, o.h.record("capture")
}
func (o owner) Acknowledge(context.Context, handoff.ACK) ([32]byte, error) {
	return [32]byte{9}, o.h.record("acknowledge")
}

// Record rules; the interrupted selection asks them once, at its planning step.
func (h *harness) Validate(handoff.Record) error { return h.record("plan") }

// Computer peer: each inspection holds its claim across visit.
func (h *harness) InspectAccess(_ context.Context, _ string, _ recovery.ComputerAccessBinding, _ [32]byte, visit func(recovery.ComputerAccessInspection) error) error {
	if err := h.record("access"); err != nil {
		return err
	}
	return errors.Join(visit(recovery.ComputerAccessInspection{}), h.record("access close"))
}
func (h *harness) InspectSettled(_ context.Context, _ recovery.ComputerRoot, _ peer.ComputerSelection, _ []recovery.ComputerSettledRecord, visit func(recovery.ComputerSettledInspection) error) error {
	if err := h.record("settled"); err != nil {
		return err
	}
	return errors.Join(visit(recovery.ComputerSettledInspection{}), h.record("settled close"))
}
func (h *harness) InspectInterrupted(_ context.Context, _ recovery.ComputerRoot, _ peer.ComputerSelection, _ []recovery.ComputerSettledRecord, visit func(recovery.ComputerInterruptedInspection) error) error {
	if err := h.record("interrupted"); err != nil {
		return err
	}
	return errors.Join(visit(recovery.ComputerInterruptedInspection{}), h.record("interrupted close"))
}
func (h *harness) InspectPreserved(context.Context, recovery.ComputerRoot, peer.ComputerSelection, []recovery.ComputerPreservedRecord, string, func(recovery.ComputerPreservedInspection) error) error {
	return h.record("preserved")
}
func (h *harness) InspectClosedEmpty(context.Context, recovery.ComputerRoot, func(recovery.ComputerEmptyInspection) error) error {
	return h.record("closed empty")
}
func (h *harness) InspectOwner(context.Context, recovery.ComputerRoot, peer.ComputerSelection, []recovery.ComputerOwnerRecord, func(recovery.ComputerOwnerInspection) error) error {
	return h.record("owner")
}
func (h *harness) InspectEmpty(context.Context, recovery.ComputerRoot) (*recovery.ComputerEmptyInspection, error) {
	return nil, h.record("empty")
}

func sequence(events ...string) []string { return events }

// claimsOpen is the acquisition and first recheck every empty recovery shares.
var claimsOpen = sequence("qualify", "task", "access", "handoff", "lifecycle", "results", "plan", "handoff verify", "lifecycle verify", "results verify", "namespaces", "interrupted")

// claimsClose is the release order: the Computer peer, the Chat claims in
// reverse, access, Task and the qualified profile last.
var claimsClose = sequence("interrupted close", "results close", "lifecycle close", "handoff close", "access close", "task close", "profile close")

func recheck() []string {
	return sequence("handoff verify", "lifecycle verify", "results verify", "namespaces")
}

func join(parts ...[]string) []string {
	var all []string
	for _, part := range parts {
		all = append(all, part...)
	}
	return all
}

func requireEvents(t *testing.T, h *harness, want []string) {
	t.Helper()
	if !reflect.DeepEqual(h.events, want) {
		t.Fatalf("events\n got %s\nwant %s", strings.Join(h.events, ", "), strings.Join(want, ", "))
	}
}

func TestInspectHoldsEveryClaimAcrossTwoRechecksThroughThePeer(t *testing.T) {
	h := &harness{}
	var seen []recovery.EmptyRecoveryInspection
	result, err := h.service().Inspect(context.Background(), InspectCommand{Input: input(), Visit: func(v recovery.EmptyRecoveryInspection) error {
		h.record("visit")
		seen = append(seen, v)
		return nil
	}})
	if err != nil || result == nil || len(seen) != 1 {
		t.Fatalf("Inspect = %v, %v after %d visits", result, err, len(seen))
	}
	requireEvents(t, h, join(claimsOpen, recheck(), sequence("visit"), recheck(), claimsClose))
	v := seen[0]
	if v.Computer != computerRoot || v.Chat != chatRoot || v.Task != taskRoot || v.HandoffSteps != 2 || v.Plan.ArchiveName != "chat-retired-"+input().Selection.OperationID || v.InterruptedRetained == nil {
		t.Fatalf("observation = %+v", v)
	}
}

func TestInspectRefusesBeforeAnyEffect(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		edit func(*recovery.EmptyRecoveryInput, *harness)
	}{
		"admission": {context.Background(), func(in *recovery.EmptyRecoveryInput, _ *harness) {
			in.Preserved = []recovery.ComputerPreservedRecord{{}}
		}},
		"cancelled": {cancelled, func(*recovery.EmptyRecoveryInput, *harness) {}},
		"invalid profile": {context.Background(), func(_ *recovery.EmptyRecoveryInput, h *harness) {
			h.fail = map[string]error{"invalid profile": recovery.EmptyRefused}
		}},
		"owner identifier":  {context.Background(), func(in *recovery.EmptyRecoveryInput, _ *harness) { in.OwnerID = "" }},
		"other build":       {context.Background(), func(in *recovery.EmptyRecoveryInput, _ *harness) { in.Selection.BuildID = "other" }},
		"other profile":     {context.Background(), func(in *recovery.EmptyRecoveryInput, _ *harness) { in.Selection.Current.ProfileID = "p2" }},
		"other parent root": {context.Background(), func(in *recovery.EmptyRecoveryInput, _ *harness) { in.Selection.Current.ParentRoot.Inode = 9 }},
	} {
		t.Run(name, func(t *testing.T) {
			h := &harness{}
			in := input()
			c.edit(&in, h)
			if result, err := h.service().Inspect(c.ctx, InspectCommand{Input: in, Visit: func(recovery.EmptyRecoveryInspection) error { t.Fatal("visited"); return nil }}); err != recovery.EmptyRefused || result != nil {
				t.Fatalf("Inspect = %v, %v", result, err)
			}
			requireEvents(t, h, nil)
		})
	}
	h := &harness{}
	if _, err := h.service().Inspect(context.Background(), InspectCommand{Input: input()}); err != recovery.EmptyRefused || len(h.events) != 0 {
		t.Fatalf("nil visitor = %v after %v", err, h.events)
	}
}

func TestInspectRefusesAnotherChatAfterQualification(t *testing.T) {
	h := &harness{}
	in := input()
	in.Selection.Current.ChatRoot.Inode = 9
	// The qualification's close joins the refusal, as it always did.
	if _, err := h.service().Inspect(context.Background(), InspectCommand{Input: in, Visit: func(recovery.EmptyRecoveryInspection) error { return nil }}); !errors.Is(err, recovery.EmptyRefused) || err.Error() != string(recovery.EmptyRefused) {
		t.Fatal(err)
	}
	requireEvents(t, h, sequence("qualify", "profile close"))
}

func TestInspectJoinsEveryCloseErrorInReverseOrder(t *testing.T) {
	lifecycle, access, profile := errors.New("lifecycle close"), errors.New("access close"), errors.New("profile close")
	h := &harness{fail: map[string]error{"lifecycle close": lifecycle, "access close": access, "profile close": profile}}
	_, err := h.service().Inspect(context.Background(), InspectCommand{Input: input(), Visit: func(recovery.EmptyRecoveryInspection) error { return nil }})
	// The innermost closes join first, and the qualified profile's last.
	if got := err.Error(); got != "lifecycle close\naccess close\nprofile close" || !errors.Is(err, lifecycle) || !errors.Is(err, access) || !errors.Is(err, profile) {
		t.Fatalf("error = %q", got)
	}
}

func TestInspectStopsAtTheFirstFailedRecheck(t *testing.T) {
	failure := errors.New("namespace changed")
	h := &harness{fail: map[string]error{"namespaces": failure}}
	_, err := h.service().Inspect(context.Background(), InspectCommand{Input: input(), Visit: func(recovery.EmptyRecoveryInspection) error { t.Fatal("visited"); return nil }})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	requireEvents(t, h, join(claimsOpen[:len(claimsOpen)-1], sequence("results close", "lifecycle close", "handoff close", "access close", "task close", "profile close")))
}

func TestHandoffCodesAreTheDomainCodes(t *testing.T) {
	if handoff.Unknown.Error() != "CHAT_HANDOFF_UNKNOWN" || recovery.EmptyRefused.Error() != "CHAT_EMPTY_RECOVERY_REFUSED" {
		t.Fatal("codes changed")
	}
}
