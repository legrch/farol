package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	deliverycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	editcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/edit"
	ledgercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/ledger"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/mapping"
	rootstate "github.com/legrch/farol/tests/support/publication"
)

// taskSelection is the Task selection a publication record carries.
type taskSelection = publicationpeer.Selection

// writeOwner is the mutation owner a runtime composes, as its neighbours ask it.
type writeOwner interface {
	Edits() *editcap.Capability
	EditWriter(mutationcap.RootID) writecap.Writer
	CommandWriter() commandcap.Writer
	Delivery(repoport.Deliveries) (*deliverycap.Capability, error)
	Retire() error
}

// SettingsMutationIngress is these composition tests' view of one mutation
// owner beside its root. Records, held and dependencies are the
// owner's own.
type SettingsMutationIngress struct {
	writeOwner
	*ledgercap.Capability[*writecap.Attempt, *commandcap.Attempt]
	computer     *ComputerIngress
	held         *mutationcap.Deps
	dependencies *capabilityport.MutationOwners
}

// owned is the owner under the view, the nil one for no view.
func (s *SettingsMutationIngress) owned() writeOwner {
	if s == nil {
		absent, _ := container.SettingsMutations(accessrepo.Root{}, nil, nil, capabilityport.MutationOwners{})
		return absent
	}
	return s.writeOwner
}

// edit makes one edit through the owner itself, in the values of a delivery.
func (s *SettingsMutationIngress) edit(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (*mutation.Outcome, error) {
	edits := make([]mutation.TextEdit, len(in.Edits))
	for i, v := range in.Edits {
		edits[i] = mutation.TextEdit{
			OldText: v.OldText,
			NewText: v.NewText,
		}
	}
	return s.owned().Edits().Execute(ctx, capabilityport.SettingsEditsExecuteParams{
		Selected: mutation.SettingsSelection{OperationID: operation},
		Input: capabilityport.EditInput{
			WorkspaceID: in.WorkspaceId,
			Authority:   mapping.PublicationFromWire(in.Publication),
			Operation: mutation.Edit{
				RelativePath:   in.RelativePath,
				ExpectedSHA256: in.ExpectedSHA256,
				Edits:          edits,
			},
		},
	})
}

// settingsReading names one original edit as its delivery reads it.
type settingsReading struct {
	mutation.SettingsSelection
	capabilityport.EditObservation
}

func (s *SettingsMutationIngress) observe(ctx context.Context, in settingsReading) (*mutation.Outcome, error) {
	return s.owned().Edits().Observe(ctx, capabilityport.SettingsEditsObserveParams{
		Selected:    in.SettingsSelection,
		Observation: in.EditObservation,
	})
}

func (s *SettingsMutationIngress) freezeForRetirement() error { return s.owned().Retire() }

func newSettingsDelivery(mutations *SettingsMutationIngress, store repoport.Deliveries) (*deliverycap.Capability, error) {
	return mutations.owned().Delivery(store)
}

// Real root/app/contract and framed Server with injected journal and native
// adapter. No profile/disk/process/Electron/provider effects occur here.
func settingsEditFixture(t *testing.T) (*SettingsMutationIngress, *settingsStoreFixture, *chatMutationJournal, *chatMutationNative, wire.ComputerSettingsEditRequest) {
	t.Helper()
	root, store, _, list := settingsFixture(t)
	store.approval.Capabilities = []authority.Capability{authority.Write}
	store.approval.Workspaces[0].Access = authority.WriteAccess
	list.Publication = root.approve(store.approval)
	deps, journal, native := chatMutationDependencies()
	joined, err := settingsMutations(root, deps)
	if err != nil {
		t.Fatal(err)
	}
	return joined, store, journal, native, wire.ComputerSettingsEditRequest{
		Publication:    list.Publication,
		WorkspaceId:    "work",
		RelativePath:   "note.md",
		ExpectedSHA256: strings.Repeat("b", 64),
		Edits: []wire.ComputerTextEdit{{
			OldText: "old",
			NewText: "new",
		}},
	}
}

func settingsRead(operation string, in wire.ComputerSettingsEditRequest) settingsReading {
	generation, _ := strconv.ParseUint(in.Publication.Generation, 10, 64)
	return settingsReading{mutation.SettingsSelection{
		OperationID:        operation,
		ComputerGeneration: generation,
	}, capabilityport.EditObservation{
		WorkspaceID:  in.WorkspaceId,
		RelativePath: in.RelativePath,
	}}
}

func TestSettingsMutationExactOwnerOneAttemptAndReadOnlyRejoin(t *testing.T) {
	s, store, j, n, in := settingsEditFixture(t)
	out, err := s.edit(context.Background(), "operation", in)
	if err != nil || out.Phase != "completed" || out.Publication != "durable" || out.Receipt == nil || out.Receipt.Replacements != 1 {
		t.Fatalf("%#v %v", out, err)
	}
	if n.calls != 1 || j.admits != 1 || j.saves != 1 || store.admits != 0 {
		t.Fatal("wrong composition or duplicate effect")
	}
	for key, record := range j.records {
		if key.Scope != mutation.ScopeOwnerSettings || key.ProfileID != "profile" || key.OwnerID != "owner" || key.ComputerID != "computer" || key.TaskID != "" || key.SessionID != "" || key.ParticipantID != "" || record.Binding().RelativePath != "note.md" {
			t.Fatal("synthetic Task or wrong target identity")
		}
	}
	if _, err = s.edit(context.Background(), "operation", in); err == nil {
		t.Fatal("root repeated operation")
	}
	store.approval.Capabilities = nil
	store.approval.Generation++
	_, _ = s.computer.rootState().Withdraw()
	for _, same := range []bool{true, false} {
		reader := s
		if !same {
			reader, err = settingsMutations(s.computer, *s.dependencies)
			if err != nil {
				t.Fatal(err)
			}
		}
		out, err = reader.observe(context.Background(), settingsRead("operation", in))
		if err != nil || out.Phase != "completed" || out.Receipt.AfterSHA256 == "" {
			t.Fatalf("rejoin %#v %v", out, err)
		}
		for _, change := range []func(*settingsReading){func(r *settingsReading) { r.RelativePath = "other" }, func(r *settingsReading) { r.WorkspaceID = "other" }, func(r *settingsReading) { r.ComputerGeneration = 4 }} {
			r := settingsRead("operation", in)
			change(&r)
			if _, err = reader.observe(context.Background(), r); err == nil {
				t.Fatal("crossed observer accepted")
			}
		}
	}
	if n.calls != 1 || j.admits != 1 || j.saves != 1 {
		t.Fatal("rejoin changed state")
	}
	s.computer.requireUnshared(t, "task", "turn")
}

// The initial exclusion check is only a fast refusal. Model a competing
// reservation after that check, during the approval read and before insertion.
// The test takes the reservation itself, not a recovery Open.
func TestSettingsMutationRechecksExclusionBeforeClaim(t *testing.T) {
	s, store, journal, native, in := settingsEditFixture(t)
	claims := operationClaims(s.computer)
	reserved := false
	store.after = func() {
		store.after = nil
		if !ledgerFree(s) {
			t.Fatal("approval read held the ledger lock")
		}
		if ledgerSize(s) != 0 || operationClaims(s.computer) != claims {
			t.Fatal("operation already admitted before approval refresh")
		}
		taken, err := s.ReserveRecovery(context.Background(), identity.ChatGPT)
		reserved = taken && err == nil
	}
	out, err := s.edit(context.Background(), "raced-edit", in)
	if !reserved || out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" {
		t.Fatal("late exclusion did not refuse the edit", reserved, out, err)
	}
	if ledgerSize(s) != 0 || operationClaims(s.computer) != claims || operationClaimed(s.computer, "raced-edit") || journal.admits != 0 || journal.saves != 0 || native.calls != 0 {
		t.Fatal("refused edit recorded a claim or dispatched an effect")
	}
	if ledgerState(s).Reserved == "" {
		t.Fatal("refused edit released another owner's reservation")
	}
}

func TestSettingsMutationRevocationAndKnownResultRemainDistinct(t *testing.T) {
	for _, stage := range []string{"before", "after admission", "after effect"} {
		t.Run(stage, func(t *testing.T) {
			s, _, j, n, in := settingsEditFixture(t)
			withdraw := func() { _, _ = s.computer.rootState().Withdraw() }
			switch stage {
			case "before":
				withdraw()
			case "after admission":
				j.beforeAdmit = withdraw
			case "after effect":
				n.after = withdraw
			}
			out, err := s.edit(context.Background(), "op", in)
			if err == nil || out != nil {
				t.Fatal("withdrawal disclosed")
			}
			if stage != "after effect" && n.calls != 0 {
				t.Fatal("native after withdrawal")
			}
			observed, err := s.observe(context.Background(), settingsRead("op", in))
			if stage == "after effect" && (err != nil || observed.Phase != "completed") {
				t.Fatalf("known result lost %#v %v", observed, err)
			}
			if stage == "after admission" && (err != nil || observed.Phase != "failed") {
				t.Fatalf("retained refusal lost %#v %v", observed, err)
			}
		})
	}
}

func TestSettingsMutationUnknownPublicationAndPendingNeverReplay(t *testing.T) {
	for _, fault := range []string{"admit before", "admit after", "save before", "save after"} {
		t.Run(fault, func(t *testing.T) {
			s, _, j, n, in := settingsEditFixture(t)
			parts := strings.Split(fault, " ")
			if parts[0] == "admit" {
				j.admitFault = parts[1]
			} else {
				j.saveFault = parts[1]
			}
			out, err := s.edit(context.Background(), "op", in)
			if parts[0] == "admit" {
				if out != nil || err == nil || n.calls != 0 {
					t.Fatal("unknown admission executed")
				}
			} else if err != nil || out.Publication != "memory_only" || out.Phase != "completed" {
				t.Fatalf("%#v %v", out, err)
			}
			if _, err = s.edit(context.Background(), "op", in); err == nil {
				t.Fatal("repeat accepted")
			}
			out, err = s.observe(context.Background(), settingsRead("op", in))
			if parts[0] == "admit" {
				if err == nil || out != nil || j.loads != 0 {
					t.Fatal("unknown downgraded by later read")
				}
			} else if err != nil || out.Publication != "memory_only" {
				t.Fatal("memory-only lost")
			}
			if j.admits != 1 || n.calls > 1 || j.saves > 1 {
				t.Fatal("replayed")
			}
		})
	}
	s, _, _, n, in := settingsEditFixture(t)
	n.after = func() {
		if _, err := s.observe(context.Background(), settingsRead("op", in)); err == nil {
			t.Fatal("pending observer settled")
		}
	}
	if _, err := s.edit(context.Background(), "op", in); err != nil {
		t.Fatal(err)
	}
}

type settingsHeldMutation struct {
	entered chan struct{}
	release chan struct{}
	effects int
}

func (n *settingsHeldMutation) Mutate(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
	close(n.entered)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-n.release:
	}
	if err := r.BeforePublish(ctx); err != nil {
		return nil, err
	}
	n.effects++
	return nil, errors.New("fixture must be withdrawn before effect")
}

// A withdrawal ends while a delivery edit of the connection is held in the
// native guard, and the held edit neither publishes nor discloses success.
func TestSettingsMutationWithdrawalWhileNativeGuardWaits(t *testing.T) {
	root, _, j, _, in := deliveryFixture(t)
	s := root.mutations
	held := &settingsHeldMutation{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	release := sync.OnceFunc(func() { close(held.release) })
	defer release()
	s.dependencies.Native = held
	type answer struct {
		offer *mutation.Outcome
		err   error
	}
	change := make(chan answer, 1)
	go func() {
		offer, err := s.edit(context.Background(), deliveryOperation, in)
		change <- answer{offer, err}
	}()
	select {
	case <-held.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("mutation never reached controlled native")
	}
	if _, err := s.computer.Deactivate(context.Background(), "withdraw"); err != nil {
		t.Fatal("withdrawal", err)
	}
	release()
	select {
	case late := <-change:
		if late.err == nil && (late.offer == nil || late.offer.Phase == "" || late.offer.Phase == "completed") {
			t.Fatalf("late mutation disclosed success %+v", late.offer)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no answer after the native mutation was released")
	}
	out, err := s.observe(context.Background(), settingsRead(deliveryOperation, in))
	if err != nil || out.Phase != "failed" || held.effects != 0 || j.admits != 1 || j.saves != 1 {
		t.Fatalf("guard lost %#v %v effects=%d", out, err, held.effects)
	}
}

func TestSettingsMutationRetirementRequiresKnownDurableSettlement(t *testing.T) {
	for _, fault := range []string{"empty", "completed", "before authority", "after effect observed", "after effect unobserved", "admit before", "admit after", "save before", "save after", "pending"} {
		t.Run(fault, func(t *testing.T) {
			s, _, j, n, in := settingsEditFixture(t)
			known := fault == "empty" || fault == "completed" || fault == "before authority" || fault == "after effect observed"
			switch fault {
			case "before authority":
				_, _ = s.computer.rootState().Withdraw()
			case "after effect observed", "after effect unobserved":
				n.after = func() { _, _ = s.computer.rootState().Withdraw() }
			case "admit before":
				j.admitFault = "before"
			case "admit after":
				j.admitFault = "after"
			case "save before":
				j.saveFault = "before"
			case "save after":
				j.saveFault = "after"
			case "pending":
				n.after = func() {
					if s.freezeForRetirement() == nil {
						t.Fatal("retired pending effect")
					}
				}
			}
			if fault != "empty" {
				_, _ = s.edit(context.Background(), "op", in)
			}
			if fault == "after effect observed" {
				if _, err := s.observe(context.Background(), settingsRead("op", in)); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.freezeForRetirement(); (err == nil) != known {
				t.Fatalf("known=%v retirement=%v", known, err)
			}
			before := n.calls
			if _, err := s.edit(context.Background(), "new-op", in); err == nil || n.calls != before {
				t.Fatal("new effect after freeze")
			}
			// A failed freeze stays failed even when a pending effect later finishes.
			if err := s.freezeForRetirement(); (err == nil) != known {
				t.Fatal("retirement outcome changed")
			}
		})
	}
}

func TestSettingsMutationPureRefusalDoesNotBlockRetirement(t *testing.T) {
	s, _, j, n, in := settingsEditFixture(t)
	in.Edits[0].NewText = in.Edits[0].OldText
	if envelope.ValidateValue("ComputerSettingsEditRequest", in) != nil {
		t.Fatal("fixture must cross closed wire validation")
	}
	var classified *domain.AuthorityFailure
	if _, err := s.edit(context.Background(), "invalid-edit", in); !errors.As(err, &classified) || classified.Code != "COMPUTER_INVALID_REQUEST" {
		t.Fatal("missing classified pure refusal", err)
	}
	if j.admits != 0 || j.saves != 0 || n.calls != 0 {
		t.Fatal("pure refusal reached effects")
	}
	in.Edits[0].NewText = "corrected"
	if _, err := s.edit(context.Background(), "invalid-edit", in); err == nil || j.admits != 0 || n.calls != 0 {
		t.Fatal("refused operation ID regained an attempt")
	}
	if err := s.freezeForRetirement(); err != nil {
		t.Fatal("pure refusal blocked retirement", err)
	}
}

// Ledger and claim-set reads and writes for the operation pins below, each
// through an operation of the ledger or of the claim set, which takes its own
// lock. A move of that state changes these helpers, not the pins.

// withClaims gives a literal root its publication service and claim set, as
// its constructor does.
func withClaims(root *ComputerIngress) *ComputerIngress {
	var err error
	root.root, root.operations, err = container.ComputerPublication(root.shared())
	if err != nil {
		panic(err)
	}
	root.typed = typedCalls()
	root.intents, root.route, err = container.ComputerIntents(root.shared(), root.root, func() *claimcap.Capability { return root.operations })
	if err != nil {
		panic(err)
	}
	return root
}

// rootState reads and sets the root publication state without its locks, as
// tests read its fields before it moved to the publication service.
func (s *ComputerIngress) rootState() rootstate.State { return rootstate.Of(s.root) }

// poison marks the root unknown, as a Store effect of unknown outcome does.
func (s *ComputerIngress) poison() {
	s.root.Poison()
}

// revoked reads the root's revocation as its claim set does.
func (s *ComputerIngress) revoked() bool { return s.rootState().Unknown() }

// known is the root's live publication record, nil without one.
func (s *ComputerIngress) known() *publication.Known { return s.rootState().Known() }

// receipt is the live record's wire receipt.
func (s *ComputerIngress) receipt() wire.ComputerAuthorityPublication {
	return mapping.PublicationToWire(s.known().Publication)
}

// publish publishes approval at a fresh fence of the root, with the Store and
// Settings revisions and the operation of receipt, and answers the
// acknowledged receipt.
func (s *ComputerIngress) publish(receipt wire.ComputerAuthorityPublication, approval authority.Approval, renewable bool) wire.ComputerAuthorityPublication {
	var selected any = &taskSelection{}
	if known := s.known(); known != nil {
		selected = known.Task
	}
	out, err := s.rootState().Publish(&s.store, publication.Known{
		Publication: mapping.PublicationFromWire(receipt),
		Approval:    approval,
		Task:        selected,
		Renewable:   renewable,
	})
	if err != nil {
		panic(err)
	}
	return mapping.PublicationToWire(out)
}

// republish publishes a new record that differs from the live one as change
// makes its receipt and approval differ, under an operation of its own.
func (s *ComputerIngress) republish(change func(*wire.ComputerAuthorityPublication, *authority.Approval)) wire.ComputerAuthorityPublication {
	known := s.known()
	receipt, approval := mapping.PublicationToWire(known.Publication), known.Approval.Clone()
	receipt.PublishOperationId += "-next"
	change(&receipt, &approval)
	return s.publish(receipt, approval, known.Renewable)
}

// approve publishes approval in place of the live record's.
func (s *ComputerIngress) approve(approval authority.Approval) wire.ComputerAuthorityPublication {
	return s.republish(func(_ *wire.ComputerAuthorityPublication, a *authority.Approval) { *a = approval.Clone() })
}

// renewable publishes the live record's approval anew with consent to renew it,
// or without.
func (s *ComputerIngress) renewable(approval authority.Approval, renewable bool) wire.ComputerAuthorityPublication {
	receipt := mapping.PublicationToWire(s.known().Publication)
	receipt.PublishOperationId += "-next"
	return s.publish(receipt, approval.Clone(), renewable)
}

// withLedger gives a literal ledger owner its ledger, as its constructor does.
// Without a root it claims through a root of its own.
func withLedger(s *SettingsMutationIngress) *SettingsMutationIngress {
	// A literal owner is composed as any other, then loses its root, identity
	// and write owners: its ledger keeps only the claim set.
	root := withClaims(&ComputerIngress{
		peer:       wire.Context{ProfileId: "profile"},
		ownerID:    "owner",
		computerID: "computer",
	})
	complete, _, _ := chatMutationDependencies()
	owner, err := settingsMutations(root, complete)
	if err != nil {
		panic(err)
	}
	*owner.held = mutationcap.Deps{Fallback: accessrepo.Clock{}}
	owner.computer = nil
	*s = *owner
	return s
}

// heldLedger runs fn once with the ledger Gate held, through a view of the
// ledger's own.
func heldLedger(s *SettingsMutationIngress, fn func(repoport.LedgerHeld[*commandcap.Attempt])) {
	commandsLedger(s).With(fn)
}

func editLedgerState(s *SettingsMutationIngress, change func(*ledger.State)) {
	heldLedger(s, func(held repoport.LedgerHeld[*commandcap.Attempt]) { change(held.State()) })
}

// ledgerState is a copy of the ledger's admission state.
func ledgerState(s *SettingsMutationIngress) (out ledger.State) {
	editLedgerState(s, func(v *ledger.State) { out = *v })
	return out
}

// ledgerFree reports whether the caller runs outside the ledger gate: a
// reading of the ledger which another goroutine makes ends. A gate that another
// holder has for a moment is waited for; one that the caller itself holds never
// comes free.
func ledgerFree(s *SettingsMutationIngress) bool {
	read := make(chan struct{})
	go func() {
		defer close(read)
		heldLedger(s, func(repoport.LedgerHeld[*commandcap.Attempt]) {})
	}()
	select {
	case <-read:
		return true
	case <-time.After(time.Second):
		return false
	}
}

func ledgerSize(s *SettingsMutationIngress) (size int) {
	heldLedger(s, func(held repoport.LedgerHeld[*commandcap.Attempt]) { size = held.Len() })
	return size
}

// ledgerOperation is what the record of one operation shows: its phase, the
// identity of a Settings edit, the error it keeps and its attempt of either
// kind. Facts is a command's attempt as the ledger's rules read it.
type ledgerOperation struct {
	Pending  bool
	Settled  bool
	Edit     *ledger.Edit
	Failure  error
	Mutation *writecap.Attempt
	Process  *commandcap.Attempt
	Facts    ledger.Process
}

// readOperation reads the record of operation in memory while the ledger gate
// is held.
func readOperation(held repoport.LedgerHeld[*commandcap.Attempt], operation string) (ledgerOperation, bool) {
	entry := held.Entry(operation)
	if entry.Missing || entry.Rested {
		return ledgerOperation{}, false
	}
	out := ledgerOperation{
		Pending: entry.Phase == ledger.Pending,
		Settled: entry.Phase == ledger.Settled,
		Edit:    entry.Edit,
		Failure: held.Failure(operation),
	}
	if attempt := held.Attempt(operation); attempt != nil {
		out.Process = attempt.Value
	}
	if entry.Process != nil {
		out.Facts = *entry.Process
	}
	return out, true
}

func ledgerRecord(s *SettingsMutationIngress, operation string) (record ledgerOperation, ok bool) {
	heldLedger(s, func(held repoport.LedgerHeld[*commandcap.Attempt]) { record, ok = readOperation(held, operation) })
	writesLedger(s).With(func(held repoport.LedgerHeld[*writecap.Attempt]) {
		if attempt := held.Attempt(operation); attempt != nil {
			record.Mutation = attempt.Value
		}
	})
	return record, ok
}

// ledgerSettled reports whether the record of operation, which must be there,
// is settled.
func ledgerSettled(s *SettingsMutationIngress, operation string) bool {
	record, ok := ledgerRecord(s, operation)
	if !ok {
		panic("no record of " + operation)
	}
	return record.Settled
}

func ledgerRecoveryReserved(s *SettingsMutationIngress) bool {
	return ledgerState(s).Reserved != ""
}

// settled is the outcome of an attempt which ended as known.
var settled = ledger.Outcome{Settled: true}

// pendEdit admits a Settings edit of operation, which is pending until its
// admission finishes.
func pendEdit(s *SettingsMutationIngress, operation string) repoport.SettingsAdmission {
	admitted, err := s.AdmitEdit(context.Background(), repoport.EditParams{
		Operation: operation,
		Edit: ledger.Edit{
			Workspace: "work",
			Path:      "note.md",
		},
	})
	if err != nil || admitted.Refusal != ledger.Admitted {
		panic(fmt.Sprint("edit not admitted: ", operation, admitted.Refusal, err))
	}
	return admitted.Admission
}

// endEdit admits a Settings edit of operation and ends it with outcome.
func endEdit(s *SettingsMutationIngress, operation string, outcome ledger.Outcome) {
	pendEdit(s, operation).Finish(context.Background(), repoport.SettingsFinishParams{
		Outcome:  outcome,
		Observer: nil,
	})
}

// admitAttempt admits attempt under operation through the view of its kind,
// which leaves it pending. A record of the operation which is there already
// stays.
func admitAttempt[A comparable](view repoport.Ledger[A], operation string, attempt A) {
	refusal, err := view.Admit(context.Background(), repoport.LedgerAdmission[A]{
		OperationID: operation,
		Attempt:     attempt,
		Decide:      func(repoport.LedgerHeld[A]) ledger.Refusal { return ledger.Admitted },
	})
	if err != nil || refusal != ledger.Admitted && refusal != ledger.Exists {
		panic(fmt.Sprint("attempt not admitted: ", operation, refusal, err))
	}
}

// endAttempt admits attempt under operation and ends it with outcome.
func endAttempt[A comparable](view repoport.Ledger[A], operation string, attempt A, outcome ledger.Outcome) {
	admitAttempt(view, operation, attempt)
	view.With(func(held repoport.LedgerHeld[A]) {
		held.Finish(repoport.LedgerFinishParams{
			ID:      operation,
			Outcome: outcome,
		})
	})
}

func commandsLedger(s *SettingsMutationIngress) repoport.Ledger[*commandcap.Attempt] {
	view, err := s.Processes()
	if err != nil {
		panic(err)
	}
	return view
}

func writesLedger(s *SettingsMutationIngress) repoport.Ledger[*writecap.Attempt] {
	view, err := s.Mutations()
	if err != nil {
		panic(err)
	}
	return view
}

// fillSettledLedger admits and ends n Settings edits, which never leave the
// ledger. They block nothing but its ceiling.
func fillSettledLedger(t *testing.T, s *SettingsMutationIngress, n int) {
	t.Helper()
	for i := range n {
		endEdit(s, fmt.Sprint("settled-filler-", i), settled)
	}
}

// claimLog is what the root's claim function claimed. The admission and the
// ledger claim through the set itself: a test names those IDs.
type claimLog struct {
	mu  sync.Mutex
	ids []string
}

func (l *claimLog) add(operation string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ids = append(l.ids, operation)
}

func (l *claimLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.ids)
}

// operationClaimed claims operation on the root's claim set and reports the
// refusal, which an ID claimed before gets. A fresh ID is spent by the
// question, so a test asks when it is done with the ID.
func operationClaimed(root *ComputerIngress, operation string) bool {
	err := root.operations.Claim(context.Background(), operation)
	if err != nil && root.revoked() {
		panic("a revoked root refuses every claim, so " + operation + " cannot be asked")
	}
	return err != nil
}

// operationClaims is how many IDs the root's claim function claimed.
func operationClaims(root *ComputerIngress) int { return len(root.claimLog.all()) }

// NF-1512-CAP (a). The ledger keeps at most 4,096 records in memory, and a
// Settings edit never leaves it. The edit that fills it succeeds; the next
// fresh edit is refused with the Settings ceiling result before it claims its operation
// ID or reaches any effect. The claim set has no such bound: a fresh claim
// outside the ledger, even of the refused ID, still succeeds.
func TestSettingsMutationLedgerCeilingRefusesBeforeClaim(t *testing.T) {
	s, _, journal, native, in := settingsEditFixture(t)
	// Real edits scan the ledger twice each, so a full run of them is
	// quadratic; settled fillers stand in for all but one.
	fillSettledLedger(t, s, 4094)
	if out, err := s.edit(context.Background(), "edit-0", in); err != nil || out == nil || out.Phase != "completed" {
		t.Fatal("settled edit failed", out, err)
	}
	if ledgerSize(s) != 4095 {
		t.Fatal("settled edits were not retained", ledgerSize(s))
	}
	last, err := s.edit(context.Background(), "last-edit", in)
	if err != nil || last == nil || last.Phase != "completed" || last.Publication != "durable" {
		t.Fatal("edit within the ceiling refused", last, err)
	}
	claims, admits, saves, calls := operationClaims(s.computer), journal.admits, journal.saves, native.calls
	out, err := s.edit(context.Background(), "over-ceiling", in)
	var classified *domain.AuthorityFailure
	if out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" || errors.As(err, &classified) {
		t.Fatal("full ledger did not return the Settings ceiling refusal", out, err)
	}
	if ledgerSize(s) != 4096 || operationClaims(s.computer) != claims ||
		journal.admits != admits || journal.saves != saves || native.calls != calls {
		t.Fatal("ceiling refusal recorded, claimed or reached an effect")
	}
	if _, ok := ledgerRecord(s, "over-ceiling"); ok {
		t.Fatal("refused edit left a record")
	}
	for _, id := range []string{"fresh-claim", "over-ceiling"} {
		if err := s.computer.claim(id); err != nil {
			t.Fatal("claim set refused a fresh ID beside a full ledger", id, err)
		}
	}
	if out, err = s.edit(context.Background(), "edit-0", in); out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" {
		t.Fatal("settled operation ID regained an attempt", out, err)
	}
}

// NF-1512-CAP (b). An ID already claimed elsewhere in this lifetime, with room
// in the ledger: the edit inserts its record first, then the claim refuses it.
// The record stays as a settled failure with the claim's refusal and no owner,
// no effect runs, the original refusal is what an observer reads, and the ID
// never regains an attempt.
func TestSettingsMutationPreclaimedOperationLeavesSettledFailure(t *testing.T) {
	s, _, journal, native, in := settingsEditFixture(t)
	if err := s.computer.claim("preclaimed"); err != nil {
		t.Fatal(err)
	}
	out, err := s.edit(context.Background(), "preclaimed", in)
	var failure *domain.WorkspaceFailure
	if out != nil || !errors.As(err, &failure) || *failure != *workspace.Unavailable().(*domain.WorkspaceFailure) {
		t.Fatal("preclaimed edit did not return the claim refusal", out, err)
	}
	record, ok := ledgerRecord(s, "preclaimed")
	change := ledger.Edit{
		Workspace:  in.WorkspaceId,
		Path:       in.RelativePath,
		Generation: 3,
	}
	if !ok || record.Pending || !record.Settled || record.Failure != err || record.Edit == nil || *record.Edit != change {
		t.Fatalf("preclaimed edit left the wrong record %#v", record)
	}
	if kept, readErr := s.ReadEdit(context.Background(), repoport.EditParams{
		Operation: "preclaimed",
		Edit:      change,
	}); readErr != nil || kept.Observer != nil {
		t.Fatalf("preclaimed edit kept an observer %#v %v", kept, readErr)
	}
	if journal.admits != 0 || journal.saves != 0 || native.calls != 0 {
		t.Fatal("preclaimed edit reached an effect")
	}
	observed, observeErr := s.observe(context.Background(), settingsRead("preclaimed", in))
	if observed != nil || observeErr != err || journal.loads != 0 {
		t.Fatal("observer did not read the retained refusal", observed, observeErr, journal.loads)
	}
	if out, err = s.edit(context.Background(), "preclaimed", in); out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" {
		t.Fatal("preclaimed operation ID regained an attempt", out, err)
	}
	if again, ok := ledgerRecord(s, "preclaimed"); !ok || again.Failure != record.Failure || !reflect.DeepEqual(again, record) || ledgerSize(s) != 1 || native.calls != 0 {
		t.Fatal("repeat changed the settled record")
	}
	if err := s.freezeForRetirement(); err != nil {
		t.Fatal("settled refusal blocked retirement", err)
	}
}

// The early exclusion check refuses before the approval renewal: a refused
// edit reads no approval, records nothing and claims nothing.
func TestSettingsMutationEarlyRefusalPrecedesRenewal(t *testing.T) {
	s, store, journal, native, in := settingsEditFixture(t)
	reads := 0
	store.after = func() { reads++ }
	claims := operationClaims(s.computer)
	if taken, err := s.ReserveRecovery(context.Background(), identity.ChatGPT); !taken || err != nil {
		t.Fatal("the empty ledger refused the reservation", err)
	}
	out, err := s.edit(context.Background(), "early", in)
	if out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" {
		t.Fatal("reserved ledger did not refuse", out, err)
	}
	if reads != 0 || ledgerSize(s) != 0 || operationClaims(s.computer) != claims || operationClaimed(s.computer, "early") || journal.admits != 0 || native.calls != 0 {
		t.Fatal("early refusal renewed, recorded or claimed", reads)
	}
}

// The closed request bounds are judged on their side of the renewal: a bad
// edit count before it, the encoded size and the generation after it. None
// records or claims.
func TestSettingsMutationBoundsKeepTheirSideOfRenewal(t *testing.T) {
	large := wire.ComputerTextEdit{
		OldText: "old",
		NewText: strings.Repeat("n", 200*1024),
	}
	many := make([]wire.ComputerTextEdit, 129)
	for i := range many {
		many[i] = wire.ComputerTextEdit{
			OldText: "old",
			NewText: "new",
		}
	}
	for _, test := range []struct {
		name    string
		change  func(*wire.ComputerSettingsEditRequest)
		renewed bool
	}{
		{"no edits", func(r *wire.ComputerSettingsEditRequest) { r.Edits = []wire.ComputerTextEdit{} }, false},
		{"too many edits", func(r *wire.ComputerSettingsEditRequest) { r.Edits = many }, false},
		{"encoded size", func(r *wire.ComputerSettingsEditRequest) {
			r.Edits = []wire.ComputerTextEdit{large, large, large}
		}, true},
		{"unsafe generation", func(r *wire.ComputerSettingsEditRequest) { r.Publication.Generation = "9007199254740992" }, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, store, journal, native, in := settingsEditFixture(t)
			reads := 0
			store.after = func() { reads++ }
			claims := operationClaims(s.computer)
			test.change(&in)
			out, err := s.edit(context.Background(), "bounded", in)
			var failure *domain.AuthorityFailure
			if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_INVALID_REQUEST" {
				t.Fatal("bound not classified", out, err)
			}
			if (reads != 0) != test.renewed || ledgerSize(s) != 0 || operationClaims(s.computer) != claims || operationClaimed(s.computer, "bounded") ||
				journal.admits != 0 || native.calls != 0 {
				t.Fatal("bound judged on the wrong side", reads)
			}
		})
	}
}

// The size of an edit is counted without its JSON, and exactly as the JSON of
// the desktop's request would be: for any text, the last size that fits is
// admitted and one byte more is refused.
func TestSettingsMutationCountsTheBytesOfTheWireRequest(t *testing.T) {
	const most = 512 * 1024
	for name, text := range map[string]string{
		"plain":   "n",
		"markup":  "<a href=\"x\">&\\</a>",
		"control": "\t\r\n\x01\u2028\u2029",
		"wide":    "яяя日本🙂",
	} {
		for _, over := range []int{0, 1} {
			s, _, _, _, in := settingsEditFixture(t)
			in.RelativePath, in.Edits = text+".md", []wire.ComputerTextEdit{{
				OldText: "old",
				NewText: text,
			}, {
				OldText: text,
				NewText: strings.Repeat("p", 256*1024),
			}, {
				OldText: "old",
				NewText: "",
			}}
			if name == "control" || name == "markup" {
				in.RelativePath = "<я>.md"
			}
			raw, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			in.Edits[2].NewText = strings.Repeat("p", most-len(raw)+over)
			if raw, _ = json.Marshal(in); len(raw) != most+over || envelope.ValidateValue("ComputerSettingsEditRequest", in) != nil {
				t.Fatal("fixture", name, len(raw))
			}
			_, err = s.edit(context.Background(), "sized", in)
			if _, admitted := ledgerRecord(s, "sized"); admitted != (over == 0) {
				t.Errorf("%s of %d bytes: admitted %v, %v", name, len(raw), admitted, err)
			}
		}
	}
}

// An observation settles only a durable terminal: a result kept in memory
// only, however often it is read, leaves retirement unknown.
func TestSettingsMutationUndurableObservationDoesNotSettle(t *testing.T) {
	for _, fault := range []string{"before", "after"} {
		t.Run(fault, func(t *testing.T) {
			s, _, journal, _, in := settingsEditFixture(t)
			journal.saveFault = fault
			if out, err := s.edit(context.Background(), "op", in); err != nil || out.Publication != "memory_only" {
				t.Fatal("fixture did not keep the result in memory", out, err)
			}
			if out, err := s.observe(context.Background(), settingsRead("op", in)); err != nil || out.Publication != "memory_only" {
				t.Fatal("memory-only result lost", out, err)
			}
			if record, ok := ledgerRecord(s, "op"); !ok || record.Settled || s.freezeForRetirement() == nil {
				t.Fatal("undurable observation settled the edit")
			}
		})
	}
}

// The mutation owner is composed only over an identified root and complete
// write owners.
func TestSettingsMutationCompositionRefusesAnIncompleteOwner(t *testing.T) {
	complete, _, _ := chatMutationDependencies()
	identified := func() *ComputerIngress {
		return withClaims(&ComputerIngress{
			peer: wire.Context{
				ProfileId:         "profile",
				BackendGeneration: "backend",
			},
			ownerID:    "owner",
			computerID: "computer",
		})
	}
	for name, change := range map[string]func(**ComputerIngress, *computerMutationDependencies){
		"root":       func(s **ComputerIngress, _ *computerMutationDependencies) { *s = nil },
		"profile":    func(s **ComputerIngress, _ *computerMutationDependencies) { (*s).peer.ProfileId = "" },
		"owner":      func(s **ComputerIngress, _ *computerMutationDependencies) { (*s).ownerID = "" },
		"computer":   func(s **ComputerIngress, _ *computerMutationDependencies) { (*s).computerID = "" },
		"repository": func(_ **ComputerIngress, d *computerMutationDependencies) { d.Repository = nil },
		"native":     func(_ **ComputerIngress, d *computerMutationDependencies) { d.Native = nil },
		"digester":   func(_ **ComputerIngress, d *computerMutationDependencies) { d.Digester = nil },
	} {
		root, deps := identified(), complete
		change(&root, &deps)
		if out, err := settingsMutations(root, deps); out != nil || !reflect.DeepEqual(err, workspace.Unavailable()) {
			t.Error(name, out, err)
		}
	}
	if out, err := settingsMutations(identified(), complete); out == nil || err != nil {
		t.Fatal(out, err)
	}
	var absent *SettingsMutationIngress
	if err := absent.freezeForRetirement(); err != nil {
		t.Fatal("a runtime without a mutation owner has nothing to retire", err)
	}
	if _, err := absent.edit(context.Background(), "operation", wire.ComputerSettingsEditRequest{}); err == nil {
		t.Fatal("an absent owner edited")
	}
}

// The ledger's rules run with the ledger lock held and take no root lock:
// reads, the edit's exclusion check and retirement complete while all four
// root locks are held.
func TestSettingsMutationLedgerRulesTakeNoRootLock(t *testing.T) {
	s, _, _, _, _ := settingsEditFixture(t)
	root := s.computer
	for _, lock := range []sync.Locker{&root.effects, &root.approvalProjection, &root.guard.mu, &root.mu} {
		lock.Lock()
		defer lock.Unlock()
	}
	done := make(chan error, 1)
	go func() {
		_, checkErr := s.CheckEdit(context.Background())
		_, readErr := s.RecoveryDisposition(context.Background(), repoport.RecoveryDispositionParams{
			Client:   identity.ChatGPT,
			Reserved: false,
		})
		done <- errors.Join(checkErr, readErr, s.freezeForRetirement())
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a ledger operation waited for a root lock")
	}
}

func TestAnAbsentOwnerRefusesAllWriters(t *testing.T) {
	absent, err := container.WriteOwner(mutationcap.Deps{}, nil, nil)
	if absent != nil || err == nil {
		t.Fatal(absent, err)
	}
	if absent.EditWriter(mutationcap.RootID{}).Editing() || absent.CommandWriter().Records != nil || absent.EditWriter(mutationcap.RootID{}).Joined {
		t.Fatal("absent owner admitted a mutation")
	}
	if err := absent.Retire(); err != nil {
		t.Fatal(err)
	}
}
