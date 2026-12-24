package inspection

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// harness fakes every inspection port and records each effect in order, so a
// test pins the exact acquisition, recheck, effect and close sequence.
type harness struct {
	events []string
	fail   map[string]error
	// observations the claims return; fixture() fills a joinable set.
	h repo.TerminatedHandoffObservation
	l repo.RecoveryLifecycleObservation
	r repo.RecoveryResultsObservation
	// rootsCalls counts Roots; movedAfter moves the Chat root from that call on.
	rootsCalls, movedAfter int
	// computerMovedAfter moves the Computer root from that Roots call on.
	computerMovedAfter int
	// chat, when set, is the qualified Chat root instead of chatRoot.
	chat      *recovery.RecoveryRoot
	life      *repo.RecoveryLifecycleInspection
	empty     *recovery.ComputerEmptyInspection
	terminals []handoff.Terminal
	settled   []recovery.ComputerSettledRecord
	visit     func(string)
	// now is the service's clock; nil is the wall clock.
	now func() time.Time
}

func (h *harness) record(event string) error {
	h.events = append(h.events, event)
	if h.visit != nil {
		h.visit(event)
	}
	return h.fail[event]
}

var (
	errInvalid     = errors.New("profile invalid")
	errUnavailable = errors.New("profile unavailable")
	profile        = recovery.RecoveryProfile{ProfileID: "profile", Root: "/synthetic/profile", Device: 11, Inode: 12}
	computerRoot   = recovery.RecoveryRoot{Path: "/synthetic/profile/computer", ProfileID: "profile", Device: 11, Inode: 15, OwnerUID: 20, Mode: 0700}
	chatRoot       = recovery.RecoveryRoot{Path: "/synthetic/profile/chat", ProfileID: "profile", Device: 11, Inode: 13, OwnerUID: 20, Mode: 0700}
	taskRoot       = recovery.RecoveryRoot{Path: "/synthetic/profile/task", ProfileID: "profile", Device: 11, Inode: 16, OwnerUID: 20, Mode: 0700}
	movedChat      = recovery.RecoveryRoot{Path: "/synthetic/profile/chat", ProfileID: "profile", Device: 11, Inode: 99, OwnerUID: 20, Mode: 0700}
)

func validID(id string) bool { return id != "" && strings.TrimSpace(id) == id }

func (h *harness) service() *Service {
	now := h.now
	if now == nil {
		now = time.Now
	}
	return New(Dependencies{Profiles: h, Namespaces: h, Journals: journals{h}, Handoffs: h, Stores: stores{h}, Recorders: h, Records: h, Computers: h,
		Rules:   Rules{Valid: func(p recovery.RecoveryProfile) bool { return p.ProfileID != "" && p.Device != 0 && p.Inode != 0 }, ValidID: validID, BuildID: "build"},
		Now:     now,
		Invalid: errInvalid, Unavailable: errUnavailable})
}

// Profiles and the qualified profile.
func (h *harness) Valid(recovery.RecoveryProfile) bool { return true }
func (h *harness) ValidPath(string) bool               { return true }
func (h *harness) Qualify(recovery.RecoveryProfile) (client.QualifiedRecoveryProfile, error) {
	if err := h.record("qualify"); err != nil {
		return nil, err
	}
	return qualified{h}, nil
}

type qualified struct{ h *harness }

func (q qualified) Roots() (recovery.RecoveryRoot, recovery.RecoveryRoot, error) {
	q.h.rootsCalls++
	if q.h.computerMovedAfter != 0 && q.h.rootsCalls >= q.h.computerMovedAfter {
		moved := computerRoot
		moved.Inode++
		return moved, chatRoot, nil
	}
	if q.h.movedAfter != 0 && q.h.rootsCalls >= q.h.movedAfter {
		return computerRoot, movedChat, nil
	}
	if q.h.chat != nil {
		return computerRoot, *q.h.chat, q.h.fail["roots"]
	}
	return computerRoot, chatRoot, q.h.fail["roots"]
}
func (q qualified) TaskRoot() (recovery.RecoveryRoot, error) { return taskRoot, nil }
func (q qualified) Close() error                             { return q.h.record("profile close") }

// Namespaces.
func (h *harness) WithTask(_ context.Context, _ recovery.RecoveryRoot, visit func() error) error {
	if err := h.record("task"); err != nil {
		return err
	}
	return errors.Join(visit(), h.record("task close"))
}
func (h *harness) Namespaces(_ context.Context, _, _, _ recovery.RecoveryRoot, steps int) error {
	if steps != h.h.Steps {
		return errors.New("namespaces inventoried another handoff length")
	}
	return h.record("namespaces")
}

// Journals and their claims.
type claim struct {
	h    *harness
	name string
}

func (c claim) Verify() error { return c.h.record(c.name + " verify") }
func (c claim) Close() error  { return c.h.record(c.name + " close") }

type handoffClaim struct{ claim }

func (c handoffClaim) Observation() (repo.TerminatedHandoffObservation, error) {
	return c.h.h, c.h.fail["handoff observation"]
}

type lifecycleClaim struct{ claim }

func (c lifecycleClaim) Observation() (repo.RecoveryLifecycleObservation, error) {
	return c.h.l, c.h.fail["lifecycle observation"]
}

type resultsClaim struct{ claim }

func (c resultsClaim) Observation() (repo.RecoveryResultsObservation, error) {
	return c.h.r, c.h.fail["results observation"]
}

// Handoff is the terminated-retirement handoff claim.
func (h *harness) Handoff(_ context.Context, _ recovery.RecoveryProfile, chat recovery.RecoveryRoot, _ journal.Scope) (repo.TerminatedHandoffClaim, error) {
	if err := h.record("handoff"); err != nil {
		return nil, err
	}
	return handoffClaim{claim{h, "handoff"}}, nil
}

// journals is the harness as the journal port.
type journals struct{ *harness }

func (journals) Handoff(context.Context, recovery.RecoveryProfile, recovery.RecoveryRoot, journal.Scope, bool) (repo.RecoveryHandoffClaim, error) {
	return nil, errors.New("closed handoff claim selected")
}

func (h *harness) Lifecycle(_ context.Context, _ recovery.RecoveryRoot, _ journal.Scope, interrupted bool) (repo.RecoveryLifecycleClaim, error) {
	if !interrupted {
		return nil, errors.New("closed lifecycle inspector selected")
	}
	if err := h.record("lifecycle"); err != nil {
		return nil, err
	}
	return lifecycleClaim{claim{h, "lifecycle"}}, nil
}
func (h *harness) Results(context.Context, recovery.RecoveryRoot, journal.Scope) (repo.RecoveryResultsClaim, error) {
	if err := h.record("results"); err != nil {
		return nil, err
	}
	return resultsClaim{claim{h, "results"}}, nil
}
func (h *harness) Acknowledged(context.Context, recovery.RecoveryProfile, recovery.RecoveryRoot, handoff.Binding, string) (repo.RecoveryAcknowledgedClaim, error) {
	return nil, h.record("acknowledged")
}
func (h *harness) Inspect(context.Context, recovery.RecoveryRoot) (*repo.RecoveryLifecycleInspection, error) {
	return h.life, h.record("lifecycle inspect")
}

// stores is the harness as the store port; only the handoff store is used.
type stores struct{ *harness }

func (s stores) Results(context.Context, recovery.RecoveryRoot, journal.Scope) (interface{ Close() error }, error) {
	return nil, s.record("results store")
}

type handoffStore struct {
	repo.HandoffStore
	h *harness
}

func (s handoffStore) Fence(context.Context) error { return s.h.record("fence") }
func (s handoffStore) Close() error                { return s.h.record("store close") }

func (h *harness) Journal(context.Context, recovery.RecoveryRoot) (repo.RecoveryJournal, error) {
	return nil, h.record("journal")
}
func (h *harness) Handoffs(context.Context, recovery.RecoveryProfile, recovery.RecoveryRoot) (repo.RecoveryHandoffStore, error) {
	if err := h.record("store"); err != nil {
		return nil, err
	}
	return handoffStore{h: h}, nil
}
func (h *harness) Gate() owner.Gate { return nil }

// Recorders.
type recorder struct{ h *harness }

func (h *harness) Open(repo.HandoffStore) (capability.HandoffRecorder, error) {
	if err := h.record("recorder"); err != nil {
		return nil, err
	}
	return recorder{h}, nil
}
func (r recorder) ObserveTerminal(_ context.Context, t handoff.Terminal) (repo.HandoffPreparation, error) {
	r.h.terminals = append(r.h.terminals, t)
	if err := r.h.record("observe"); err != nil {
		return nil, err
	}
	return preparation{r.h}, nil
}

// preparation is the provisional step the fake recorder returns. Abandoning it
// fences the store, so it records "fence".
type preparation struct{ h *harness }

func (p preparation) Finalize(context.Context) (*repo.HandoffHead, error) {
	return nil, p.h.record("finalize")
}
func (p preparation) Abandon(context.Context) error { return p.h.record("fence") }

// Record rules: the handoff owner's canonical validator unless a test fails it.
func (h *harness) Validate(r handoff.Record) error {
	if err := h.fail["validate"]; err != nil {
		return err
	}
	return chathandoff.ValidateRecord(r)
}

// Computer peer: each inspection holds its claim across visit.
func (h *harness) InspectAccess(_ context.Context, _ string, _ recovery.ComputerAccessBinding, _ [32]byte, visit func(recovery.ComputerAccessInspection) error) error {
	if err := h.record("access"); err != nil {
		return err
	}
	return errors.Join(visit(recovery.ComputerAccessInspection{Digest: [32]byte{5}}), h.record("access close"))
}
func (h *harness) InspectSettled(_ context.Context, _ recovery.ComputerRoot, _ peer.ComputerSelection, expected []recovery.ComputerSettledRecord, visit func(recovery.ComputerSettledInspection) error) error {
	h.settled = expected
	if err := h.record("settled"); err != nil {
		return err
	}
	return errors.Join(visit(recovery.ComputerSettledInspection{LockInode: 1}), h.record("settled close"))
}
func (h *harness) InspectInterrupted(context.Context, recovery.ComputerRoot, peer.ComputerSelection, []recovery.ComputerSettledRecord, func(recovery.ComputerInterruptedInspection) error) error {
	return h.record("interrupted")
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
	return h.empty, h.record("empty")
}

func requireEvents(t *testing.T, h *harness, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(h.events, want) {
		t.Fatalf("events\n got %s\nwant %s", strings.Join(h.events, ", "), strings.Join(want, ", "))
	}
}

func TestHandoffCodesAreTheDomainCodes(t *testing.T) {
	if handoff.Refused.Error() != "CHAT_HANDOFF_REFUSED" || handoff.Invalid.Error() != "CHAT_HANDOFF_INVALID" || handoff.Unknown.Error() != "CHAT_HANDOFF_UNKNOWN" {
		t.Fatal("handoff codes changed")
	}
}
