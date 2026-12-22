package inspection

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

// harness fakes every inspection port and records each effect in order, so a
// test pins the exact acquisition, recheck, effect and close sequence.
type harness struct {
	events []string
	fail   map[string]error
	// observations the claims return; fixture() fills a joinable set.
	h port.TerminatedHandoffObservation
	l port.RecoveryLifecycleObservation
	r port.RecoveryResultsObservation
	// rootsCalls counts Roots; movedAfter moves the Chat root from that call on.
	rootsCalls, movedAfter int
	// computerMovedAfter moves the Computer root from that Roots call on.
	computerMovedAfter int
	// chat, when set, is the qualified Chat root instead of chatRoot.
	chat      *port.RecoveryRoot
	life      *port.RecoveryLifecycleInspection
	empty     *port.ComputerEmptyInspection
	terminals []port.HandoffTerminal
	settled   []port.ComputerSettledRecord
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
	profile        = port.RecoveryProfile{ProfileID: "profile", Root: "/synthetic/profile", Device: 11, Inode: 12}
	computerRoot   = port.RecoveryRoot{Path: "/synthetic/profile/computer", ProfileID: "profile", Device: 11, Inode: 15, OwnerUID: 20, Mode: 0700}
	chatRoot       = port.RecoveryRoot{Path: "/synthetic/profile/chat", ProfileID: "profile", Device: 11, Inode: 13, OwnerUID: 20, Mode: 0700}
	taskRoot       = port.RecoveryRoot{Path: "/synthetic/profile/task", ProfileID: "profile", Device: 11, Inode: 16, OwnerUID: 20, Mode: 0700}
	movedChat      = port.RecoveryRoot{Path: "/synthetic/profile/chat", ProfileID: "profile", Device: 11, Inode: 99, OwnerUID: 20, Mode: 0700}
)

func validID(id string) bool { return id != "" && strings.TrimSpace(id) == id }

func (h *harness) service() *Service {
	now := h.now
	if now == nil {
		now = time.Now
	}
	return New(Dependencies{Profiles: h, Namespaces: h, Journals: journals{h}, Handoffs: h, Stores: stores{h}, Recorders: h, Records: h, Computers: h,
		Rules:   Rules{Valid: func(p port.RecoveryProfile) bool { return p.ProfileID != "" && p.Device != 0 && p.Inode != 0 }, ValidID: validID, BuildID: "build"},
		Now:     now,
		Invalid: errInvalid, Unavailable: errUnavailable})
}

// Profiles and the qualified profile.
func (h *harness) Valid(port.RecoveryProfile) bool { return true }
func (h *harness) ValidPath(string) bool           { return true }
func (h *harness) Qualify(port.RecoveryProfile) (port.QualifiedRecoveryProfile, error) {
	if err := h.record("qualify"); err != nil {
		return nil, err
	}
	return qualified{h}, nil
}

type qualified struct{ h *harness }

func (q qualified) Roots() (port.RecoveryRoot, port.RecoveryRoot, error) {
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
func (q qualified) TaskRoot() (port.RecoveryRoot, error) { return taskRoot, nil }
func (q qualified) Close() error                         { return q.h.record("profile close") }

// Namespaces.
func (h *harness) WithTask(_ context.Context, _ port.RecoveryRoot, visit func() error) error {
	if err := h.record("task"); err != nil {
		return err
	}
	return errors.Join(visit(), h.record("task close"))
}
func (h *harness) Namespaces(_ context.Context, _, _, _ port.RecoveryRoot, steps int) error {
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

func (c handoffClaim) Observation() (port.TerminatedHandoffObservation, error) {
	return c.h.h, c.h.fail["handoff observation"]
}

type lifecycleClaim struct{ claim }

func (c lifecycleClaim) Observation() (port.RecoveryLifecycleObservation, error) {
	return c.h.l, c.h.fail["lifecycle observation"]
}

type resultsClaim struct{ claim }

func (c resultsClaim) Observation() (port.RecoveryResultsObservation, error) {
	return c.h.r, c.h.fail["results observation"]
}

// Handoff is the terminated-retirement handoff claim.
func (h *harness) Handoff(_ context.Context, _ port.RecoveryProfile, chat port.RecoveryRoot, _ port.JournalScope) (port.TerminatedHandoffClaim, error) {
	if err := h.record("handoff"); err != nil {
		return nil, err
	}
	return handoffClaim{claim{h, "handoff"}}, nil
}

// journals is the harness as the journal port.
type journals struct{ *harness }

func (journals) Handoff(context.Context, port.RecoveryProfile, port.RecoveryRoot, port.JournalScope, bool) (port.RecoveryHandoffClaim, error) {
	return nil, errors.New("closed handoff claim selected")
}

func (h *harness) Lifecycle(_ context.Context, _ port.RecoveryRoot, _ port.JournalScope, interrupted bool) (port.RecoveryLifecycleClaim, error) {
	if !interrupted {
		return nil, errors.New("closed lifecycle inspector selected")
	}
	if err := h.record("lifecycle"); err != nil {
		return nil, err
	}
	return lifecycleClaim{claim{h, "lifecycle"}}, nil
}
func (h *harness) Results(context.Context, port.RecoveryRoot, port.JournalScope) (port.RecoveryResultsClaim, error) {
	if err := h.record("results"); err != nil {
		return nil, err
	}
	return resultsClaim{claim{h, "results"}}, nil
}
func (h *harness) Acknowledged(context.Context, port.RecoveryProfile, port.RecoveryRoot, port.HandoffBinding, string) (port.RecoveryAcknowledgedClaim, error) {
	return nil, h.record("acknowledged")
}
func (h *harness) Inspect(context.Context, port.RecoveryRoot) (*port.RecoveryLifecycleInspection, error) {
	return h.life, h.record("lifecycle inspect")
}

// stores is the harness as the store port; only the handoff store is used.
type stores struct{ *harness }

func (s stores) Results(context.Context, port.RecoveryRoot, port.JournalScope) (interface{ Close() error }, error) {
	return nil, s.record("results store")
}

type handoffStore struct {
	port.HandoffStore
	h *harness
}

func (s handoffStore) Fence(context.Context) error { return s.h.record("fence") }
func (s handoffStore) Close() error                { return s.h.record("store close") }

func (h *harness) Journal(context.Context, port.RecoveryRoot) (port.RecoveryJournal, error) {
	return nil, h.record("journal")
}
func (h *harness) Handoffs(context.Context, port.RecoveryProfile, port.RecoveryRoot) (port.RecoveryHandoffStore, error) {
	if err := h.record("store"); err != nil {
		return nil, err
	}
	return handoffStore{h: h}, nil
}
func (h *harness) Gate() port.Gate { return nil }

// Recorders.
type recorder struct{ h *harness }

func (h *harness) Open(port.HandoffStore) (port.HandoffRecorder, error) {
	if err := h.record("recorder"); err != nil {
		return nil, err
	}
	return recorder{h}, nil
}
func (r recorder) ObserveTerminal(_ context.Context, t port.HandoffTerminal) (port.HandoffPreparation, error) {
	r.h.terminals = append(r.h.terminals, t)
	if err := r.h.record("observe"); err != nil {
		return nil, err
	}
	return preparation{r.h}, nil
}

// preparation is the provisional step the fake recorder returns. Abandoning it
// fences the store, so it records "fence".
type preparation struct{ h *harness }

func (p preparation) Finalize(context.Context) (*port.HandoffHead, error) {
	return nil, p.h.record("finalize")
}
func (p preparation) Abandon(context.Context) error { return p.h.record("fence") }

// Record rules: the handoff owner's canonical validator unless a test fails it.
func (h *harness) Validate(r port.HandoffRecord) error {
	if err := h.fail["validate"]; err != nil {
		return err
	}
	return chathandoff.ValidateRecord(r)
}

// Computer peer: each inspection holds its claim across visit.
func (h *harness) InspectAccess(_ context.Context, _ string, _ port.ComputerAccessBinding, _ [32]byte, visit func(port.ComputerAccessInspection) error) error {
	if err := h.record("access"); err != nil {
		return err
	}
	return errors.Join(visit(port.ComputerAccessInspection{Digest: [32]byte{5}}), h.record("access close"))
}
func (h *harness) InspectSettled(_ context.Context, _ port.ComputerRoot, _ port.ComputerSelection, expected []port.ComputerSettledRecord, visit func(port.ComputerSettledInspection) error) error {
	h.settled = expected
	if err := h.record("settled"); err != nil {
		return err
	}
	return errors.Join(visit(port.ComputerSettledInspection{LockInode: 1}), h.record("settled close"))
}
func (h *harness) InspectInterrupted(context.Context, port.ComputerRoot, port.ComputerSelection, []port.ComputerSettledRecord, func(port.ComputerInterruptedInspection) error) error {
	return h.record("interrupted")
}
func (h *harness) InspectPreserved(context.Context, port.ComputerRoot, port.ComputerSelection, []port.ComputerPreservedRecord, string, func(port.ComputerPreservedInspection) error) error {
	return h.record("preserved")
}
func (h *harness) InspectClosedEmpty(context.Context, port.ComputerRoot, func(port.ComputerEmptyInspection) error) error {
	return h.record("closed empty")
}
func (h *harness) InspectOwner(context.Context, port.ComputerRoot, port.ComputerSelection, []port.ComputerOwnerRecord, func(port.ComputerOwnerInspection) error) error {
	return h.record("owner")
}
func (h *harness) InspectEmpty(context.Context, port.ComputerRoot) (*port.ComputerEmptyInspection, error) {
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
