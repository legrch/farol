package boot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computercapability "github.com/legrch/farol/modules/computer/app/ports/capability"
	computerstore "github.com/legrch/farol/modules/computer/app/ports/store"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/domain/authority"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	stageinfra "github.com/legrch/farol/modules/computer/infra/stage"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// settingsMutationOperation is the data of one ledger record, which only the
// test seam reaches.
type settingsMutationOperation = operationsvc.Fields[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt]

// taskSelection is the Task selection a publication record carries.
type taskSelection = taskpublication.Selection[codexclient.AuthoritySnapshot]

// SettingsMutationIngress is these composition tests' view of one mutation
// owner beside its root. dependencies and selftest are the owner's own.
type SettingsMutationIngress struct {
	*settingsdesktop.Owner
	computer     *ComputerIngress
	dependencies *computercapability.RelayMutations
	selftest     *selftestsvc.Service
}

// viewMutations is the view of owner, nil for none.
func viewMutations(owner *settingsdesktop.Owner) *SettingsMutationIngress {
	if owner == nil {
		return nil
	}
	computer, _ := owner.Root.(*ComputerIngress)
	return &SettingsMutationIngress{Owner: owner, computer: computer, dependencies: &owner.Writes, selftest: owner.SelfTest}
}

func settingsMutationIngress(computer *ComputerIngress, d computercapability.RelayMutations) (*SettingsMutationIngress, error) {
	owner, err := settingsMutations(computer, d)
	return viewMutations(owner), err
}

// owned is the owner under the view, nil for no view.
func (s *SettingsMutationIngress) owned() *settingsdesktop.Owner {
	if s == nil {
		return nil
	}
	return s.Owner
}

func (s *SettingsMutationIngress) edit(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error) {
	return s.owned().Edit(ctx, operation, in)
}

func (s *SettingsMutationIngress) observe(ctx context.Context, in wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error) {
	return s.owned().Observe(ctx, in)
}

func (s *SettingsMutationIngress) freezeForRetirement() error { return s.owned().Retire() }

func (s *SettingsMutationIngress) mutation() settingsdesktop.Mutation { return s.owned().Mutation() }

func (s *SettingsMutationIngress) selfTestOwner() selftestdesktop.Owner {
	return selftestdesktop.Owner(s.owned().Scratch())
}

func newSettingsDelivery(mutations *SettingsMutationIngress, store delivery.Store) (*delivery.Delivery, error) {
	return mutations.owned().Delivery(store)
}

// Real root/app/contract and framed Server with injected journal and native
// adapter. No profile/disk/process/Electron/provider effects occur here.
func settingsEditFixture(t *testing.T) (*SettingsMutationIngress, *settingsStoreFixture, *chatMutationJournal, *chatMutationNative, wire.ComputerSettingsEditRequest) {
	t.Helper()
	root, store, _, list := settingsFixture(t)
	store.approval.Capabilities = []authority.Capability{authority.Write}
	store.approval.Workspaces[0].Access = authority.WriteAccess
	root.known().Approval = store.approval.Clone()
	deps, journal, native := chatMutationDependencies()
	joined, err := settingsMutationIngress(root, deps)
	if err != nil {
		t.Fatal(err)
	}
	return joined, store, journal, native, wire.ComputerSettingsEditRequest{Publication: list.Publication, WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: strings.Repeat("b", 64), Edits: []wire.ComputerTextEdit{{OldText: "old", NewText: "new"}}}
}

func settingsRead(operation string, in wire.ComputerSettingsEditRequest) wire.ComputerSettingsMutationRead {
	return wire.ComputerSettingsMutationRead{OperationId: operation, WorkspaceId: in.WorkspaceId, RelativePath: in.RelativePath, ComputerGeneration: in.Publication.Generation}
}
func TestSettingsMutationExactOwnerOneAttemptAndReadOnlyRejoin(t *testing.T) {
	s, store, j, n, in := settingsEditFixture(t)
	out, err := s.edit(context.Background(), "operation", in)
	if err != nil || out.Phase != "completed" || out.Publication != "durable" || out.Receipt == nil || out.Receipt.Replacements != 1 {
		t.Fatalf("%#v %v", out, err)
	}
	if n.calls != 1 || j.admits != 1 || j.saves != 1 || store.admits != 0 || s.computer.reads().Chat() != nil || s.computer.consumed() != 0 {
		t.Fatal("wrong composition or duplicate effect")
	}
	for key, record := range j.records {
		if key.Scope != state.ScopeOwnerSettings || key.ProfileID != "profile" || key.OwnerID != "owner" || key.ComputerID != "computer" || key.TaskID != "" || key.SessionID != "" || key.ParticipantID != "" || record.Binding().RelativePath != "note.md" {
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
			reader, err = settingsMutationIngress(s.computer, *s.dependencies)
			if err != nil {
				t.Fatal(err)
			}
		}
		out, err = reader.observe(context.Background(), settingsRead("operation", in))
		if err != nil || out.Phase != "completed" || out.Receipt.AfterSHA256 == "" {
			t.Fatalf("rejoin %#v %v", out, err)
		}
		for _, change := range []func(*wire.ComputerSettingsMutationRead){func(r *wire.ComputerSettingsMutationRead) { r.RelativePath = "other" }, func(r *wire.ComputerSettingsMutationRead) { r.WorkspaceId = "other" }, func(r *wire.ComputerSettingsMutationRead) { r.ComputerGeneration = "4" }} {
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
}

// The initial exclusion check is only a fast refusal. Model a competing
// reservation after that check, during the approval read and before insertion.
// The fixture injects ledger state, not a recovery Open or a native self-test.
func TestSettingsMutationRechecksExclusionBeforeClaim(t *testing.T) {
	for _, gate := range []string{"recovery", "scratch"} {
		t.Run(gate, func(t *testing.T) {
			s, store, journal, native, in := settingsEditFixture(t)
			claims := s.computer.claims().Len()
			reserved := false
			store.after = func() {
				store.after = nil
				if !s.fixture().TryLock() {
					t.Fatal("approval read held the ledger lock")
				}
				defer s.fixture().Gate().Unlock()
				if len(s.fixture().Records()) != 0 || s.computer.claims().Len() != claims {
					t.Fatal("operation already admitted before approval refresh")
				}
				if gate == "recovery" {
					s.fixture().State().Reserved = true
				} else {
					s.staging().SetStagePending(true)
				}
				reserved = true
			}
			out, err := s.edit(context.Background(), "raced-edit", in)
			if !reserved || out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" {
				t.Fatal("late exclusion did not refuse the edit", reserved, out, err)
			}
			if len(s.fixture().Records()) != 0 || s.computer.claims().Len() != claims || journal.admits != 0 || journal.saves != 0 || native.calls != 0 {
				t.Fatal("refused edit recorded a claim or dispatched an effect")
			}
			if gate == "recovery" && !s.fixture().State().Reserved || gate == "scratch" && !s.staging().StagePending() {
				t.Fatal("refused edit released another owner's reservation")
			}
		})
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
	entered, release chan struct{}
	effects          int
}

func (n *settingsHeldMutation) Mutate(ctx context.Context, r computerstore.MutationRequest) (*computerstore.MutationReceipt, error) {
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

// Withdrawal is served on the connection whose delivery edit is held in the
// native guard, and the held edit neither publishes nor discloses success.
func TestSettingsMutationWireWithdrawsWhileNativeGuardWaits(t *testing.T) {
	root, _, j, _, in := deliveryFixture(t)
	s := root.mutations
	held := &settingsHeldMutation{entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(held.release) })
	defer release()
	s.dependencies.Native = held
	methods := s.computer.Methods()
	maps.Copy(methods, root.Methods())
	p := taskWireTestConnectMethods(t, methods, s.computer.peer)
	send := func(method, operation string, body any) string {
		p.sequence++
		id := wireTestID(p.sequence)
		raw, _ := json.Marshal(body)
		frame, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: wire.Call{Context: &p.scope, OperationId: taskWireOptional(operation), Body: raw}})
		if err != nil {
			t.Fatal(err)
		}
		written := make(chan error, 1)
		go func() { written <- ipc.WriteFrame(p.in, frame) }()
		select {
		case err = <-written:
		case <-time.After(5 * time.Second):
			t.Fatal(method, "was not taken off the connection")
		}
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	receive := func(id string) wire.Outcome {
		type frame struct {
			raw []byte
			err error
		}
		read := make(chan frame, 1)
		go func() { raw, err := ipc.ReadFrame(p.out); read <- frame{raw, err} }()
		select {
		case got := <-read:
			var response wire.Response
			if got.err != nil || json.Unmarshal(got.raw, &response) != nil || response.Id == nil || *response.Id != id || response.Result == nil {
				t.Fatalf("expected %s: %s %v", id, got.raw, got.err)
			}
			return *response.Result
		case <-time.After(5 * time.Second):
			t.Fatal("no response while the native mutation waits", id)
		}
		return wire.Outcome{}
	}
	edit := send("computer.settings.delivery.apply", deliveryOperation, in)
	select {
	case <-held.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("mutation never reached controlled native")
	}
	if out := receive(send("computer.authority.deactivate", "withdraw", wire.Empty{})); out.Status != "ok" {
		t.Fatalf("withdrawal %+v", out)
	}
	release()
	late := receive(edit)
	var delivered wire.SettingsDeliveryResult
	if late.Status == "ok" && (json.Unmarshal(late.Data, &delivered) != nil || delivered.Result.Phase == "completed") {
		t.Fatalf("late mutation disclosed success %+v", late)
	}
	out, err := s.observe(context.Background(), settingsRead(deliveryOperation, in.Request))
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
	if desktop.ValidateValue("ComputerSettingsEditRequest", in) != nil {
		t.Fatal("fixture must cross closed wire validation")
	}
	var classified *mutationct.Failure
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

// Ledger and claim-set reads and writes for the operation pins below. Each
// takes the lock that guards its state today; a move of that state changes
// these helpers, not the pins.
// fixture reads the operation ledger without its lock, as tests read its
// fields before the ledger moved.
func (s *SettingsMutationIngress) fixture() operationsvc.RecordsFixture[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt] {
	return operationsvc.RecordsFixtureOf(s.Records)
}

// claims reads the root's claim set without its lock.
func (s *ComputerIngress) claims() operationsvc.Fixture { return operationsvc.FixtureOf(s.operations) }

// withClaims gives a literal root its publication service and claim set, as
// its constructor does.
func withClaims(root *ComputerIngress) *ComputerIngress {
	service, err := computerRoot(root)
	if err != nil {
		panic(err)
	}
	root.root = service
	root.intents, err = computerIntents(root)
	if err != nil {
		panic(err)
	}
	return root
}

// rootState reads and sets the root publication state without its locks, as
// tests read its fields before it moved to the publication service.
func (s *ComputerIngress) rootState() publication.Fixture { return publication.FixtureOf(s.root) }

// withRenewalCurrent runs inspect while scope is current, as a refresh does.
func (s *ComputerIngress) withRenewalCurrent(ctx context.Context, scope *publication.Renewal, inspect func() error) error {
	return s.rootState().WithRenewalCurrent(ctx, scope, inspect)
}

// poison marks the root unknown, as a Store effect of unknown outcome does.
func (s *ComputerIngress) poison() {
	_, _ = s.root.Poison(context.Background(), publication.PoisonCommand{})
}

// revoked reads the root's revocation as its claim set does.
func (s *ComputerIngress) revoked() bool { return s.rootState().Revoked() }

// known is the root's live publication record, nil without one.
func (s *ComputerIngress) known() *publication.Known { return s.rootState().Known() }

// setKnown replaces the root's publication record.
func (s *ComputerIngress) setKnown(known *publication.Known) { s.rootState().SetKnown(known) }

// receipt is the live record's wire receipt.
func (s *ComputerIngress) receipt() wire.ComputerAuthorityPublication {
	return connectordesktop.PublicationToWire(s.known().Publication)
}

// task is the live record's Task selection, which tests may mutate.
func (s *ComputerIngress) task() *taskSelection { return s.known().Task.(*taskSelection) }

// attachedRenewal is the root's attached renewal.
func (s *ComputerIngress) attachedRenewal() *publication.Renewal { return s.rootState().Renewal() }

// withKnown installs a publication record on a literal root, as Publish
// does.
func withKnown(root *ComputerIngress, receipt wire.ComputerAuthorityPublication, approval authority.Approval) *ComputerIngress {
	root.setKnown(&publication.Known{Publication: connectordesktop.PublicationFromWire(receipt), Approval: approval, Task: &taskSelection{}})
	return root
}

// withLedger gives a literal ledger owner its ledger, as its constructor does,
// holding records. Without a root it claims through a root of its own.
func withLedger(s *SettingsMutationIngress, records map[string]*settingsMutationOperation) *SettingsMutationIngress {
	// A literal owner is composed as any other, then loses its root, identity
	// and write owners: its ledger keeps only the claim set.
	root := withClaims(&ComputerIngress{peer: wire.Context{ProfileId: "profile"}, ownerID: "owner", computerID: "computer"})
	complete, _, _ := chatMutationDependencies()
	owner, err := settingsMutations(root, complete)
	if err != nil {
		panic(err)
	}
	owner.OwnerDependencies = settingsdesktop.OwnerDependencies{Claim: root.claim, Claims: root.operations, Fallback: accessrepo.Clock{}}
	*s = *viewMutations(owner)
	for id, record := range records {
		s.fixture().Put(id, record)
	}
	return s
}

func ledgerSize(s *SettingsMutationIngress) int {
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	return len(s.fixture().Records())
}

func ledgerRecord(s *SettingsMutationIngress, operation string) (settingsMutationOperation, bool) {
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	record := s.fixture().Records()[operation]
	if record == nil {
		return settingsMutationOperation{}, false
	}
	return *record, true
}

func ledgerRecoveryReserved(s *SettingsMutationIngress) bool {
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	return s.fixture().State().Reserved
}

// fillSettledLedger inserts n settled records with no owner, the state a
// known pure refusal leaves. They block nothing but the ledger ceiling.
func fillSettledLedger(t *testing.T, s *SettingsMutationIngress, n int) {
	t.Helper()
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	for i := range n {
		s.fixture().Put(fmt.Sprint("settled-filler-", i), &settingsMutationOperation{Settled: true})
	}
}

func dropLedgerRecord(s *SettingsMutationIngress, operation string) {
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	s.fixture().Delete(operation)
}

func operationClaimed(root *ComputerIngress, operation string) bool {
	root.mu.Lock()
	defer root.mu.Unlock()
	return root.claims().State(operation) != fence.Absent
}

func operationClaims(root *ComputerIngress) int {
	root.mu.Lock()
	defer root.mu.Unlock()
	return root.claims().Len()
}

// NF-1512-CAP (a). The ledger keeps at most 4,096 records of this lifetime,
// settled ones included. The edit that fills it succeeds; the next fresh edit
// is refused with the Settings ceiling result before it claims its operation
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
	var classified *mutationct.Failure
	if out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" || errors.As(err, &classified) {
		t.Fatal("full ledger did not return the Settings ceiling refusal", out, err)
	}
	if ledgerSize(s) != 4096 || operationClaimed(s.computer, "over-ceiling") || operationClaims(s.computer) != claims ||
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
	var failure *workspacect.Failure
	if out != nil || !errors.As(err, &failure) || *failure != *workspacect.StoreUnavailable().(*workspacect.Failure) {
		t.Fatal("preclaimed edit did not return the claim refusal", out, err)
	}
	record, ok := ledgerRecord(s, "preclaimed")
	if !ok || record.Pending || !record.Settled || record.Failure != err || record.Observer != nil || record.ConnectorScope ||
		record.Workspace != in.WorkspaceId || record.Path != in.RelativePath || record.Generation != 3 {
		t.Fatalf("preclaimed edit left the wrong record %#v", record)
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
	if again, ok := ledgerRecord(s, "preclaimed"); !ok || again != record || ledgerSize(s) != 1 || native.calls != 0 {
		t.Fatal("repeat changed the settled record")
	}
	if err := s.freezeForRetirement(); err != nil {
		t.Fatal("settled refusal blocked retirement", err)
	}
}

// withStaging configures s's stage owner as its runtime does: the staging
// baseline, the owner when there is one, and the stage lifetime.
func withStaging(s *SettingsMutationIngress, baseline bool, owner *stageinfra.Owner, lifetime context.Context) *SettingsMutationIngress {
	var o selftestsvc.StageOwner
	if owner != nil {
		o = owner
	}
	_, _ = s.selftest.Configure(context.Background(), selftestsvc.ConfigureCommand{Baseline: baseline, Owner: o, Lifetime: lifetime})
	return s
}

// withStagingLedger is a literal ledger owner holding records whose stage
// owner is configured.
func withStagingLedger(baseline bool, owner *stageinfra.Owner, lifetime context.Context, records map[string]*settingsMutationOperation) *SettingsMutationIngress {
	return withStaging(withLedger(&SettingsMutationIngress{}, records), baseline, owner, lifetime)
}

// staging reads and sets the self-test state without the ledger lock.
func (s *SettingsMutationIngress) staging() selftestsvc.StateFixture {
	return selftestsvc.FixtureOf(s.selftest)
}

// runState reads a run's guarded state without the ledger lock; editRun
// changes it.
func runState(run *selfTestRunLease) selftestsvc.RunFixture { return selftestsvc.RunFixtureOf(run) }
func editRun(run *selfTestRunLease, edit func(*selftestsvc.RunFixture)) {
	selftestsvc.EditRun(run, edit)
}

// The early exclusion check refuses before the approval renewal: a refused
// edit reads no approval, records nothing and claims nothing.
func TestSettingsMutationEarlyRefusalPrecedesRenewal(t *testing.T) {
	s, store, journal, native, in := settingsEditFixture(t)
	reads := 0
	store.after = func() { reads++ }
	claims := s.computer.claims().Len()
	s.fixture().State().Reserved = true
	out, err := s.edit(context.Background(), "early", in)
	if out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" {
		t.Fatal("reserved ledger did not refuse", out, err)
	}
	if reads != 0 || ledgerSize(s) != 0 || s.computer.claims().Len() != claims || journal.admits != 0 || native.calls != 0 {
		t.Fatal("early refusal renewed, recorded or claimed", reads)
	}
}

// The closed request bounds are judged on their side of the renewal: a bad
// edit count before it, the encoded size and the generation after it. None
// records or claims.
func TestSettingsMutationBoundsKeepTheirSideOfRenewal(t *testing.T) {
	large := wire.ComputerTextEdit{OldText: "old", NewText: strings.Repeat("n", 200*1024)}
	many := make([]wire.ComputerTextEdit, 257)
	for i := range many {
		many[i] = wire.ComputerTextEdit{OldText: "old", NewText: "new"}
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
			claims := s.computer.claims().Len()
			test.change(&in)
			out, err := s.edit(context.Background(), "bounded", in)
			var failure *mutationct.Failure
			if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_INVALID_REQUEST" {
				t.Fatal("bound not classified", out, err)
			}
			if (reads != 0) != test.renewed || ledgerSize(s) != 0 || s.computer.claims().Len() != claims || journal.admits != 0 || native.calls != 0 {
				t.Fatal("bound judged on the wrong side", reads)
			}
		})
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
		return withClaims(&ComputerIngress{peer: wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, ownerID: "owner", computerID: "computer"})
	}
	for name, edit := range map[string]func(**ComputerIngress, *computerMutationDependencies){
		"root":       func(s **ComputerIngress, _ *computerMutationDependencies) { *s = nil },
		"profile":    func(s **ComputerIngress, _ *computerMutationDependencies) { (*s).peer.ProfileId = "" },
		"owner":      func(s **ComputerIngress, _ *computerMutationDependencies) { (*s).ownerID = "" },
		"computer":   func(s **ComputerIngress, _ *computerMutationDependencies) { (*s).computerID = "" },
		"repository": func(_ **ComputerIngress, d *computerMutationDependencies) { d.Repository = nil },
		"native":     func(_ **ComputerIngress, d *computerMutationDependencies) { d.Native = nil },
		"digester":   func(_ **ComputerIngress, d *computerMutationDependencies) { d.Digester = nil },
	} {
		root, deps := identified(), complete
		edit(&root, &deps)
		if out, err := settingsMutationIngress(root, deps); out != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Error(name, out, err)
		}
	}
	if out, err := settingsMutationIngress(identified(), complete); out == nil || err != nil {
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
		_, readErr := s.RecoveryDisposition(context.Background(), false)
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

// A publication whose Store status cannot confirm the write is unknown under
// its own code and poisons the root.
func TestPublicationWithoutConfirmedStoreStateIsUnknown(t *testing.T) {
	p := newTaskPublicationFixture(t)
	p.ingress.store = unconfirmedPublicationStore{p.store}
	out, err := p.publishOnce(t, "unconfirmed", nil)
	if out != nil || err == nil || err.Error() != "COMPUTER_PUBLICATION_UNKNOWN" || p.store.updates != 1 || !p.ingress.rootState().Unknown() {
		t.Fatal(out, err, p.store.updates)
	}
}

type unconfirmedPublicationStore struct{ *taskPublicationStore }

func (s unconfirmedPublicationStore) Status(ctx context.Context) (accessrepo.Status, error) {
	status, err := s.taskPublicationStore.Status(ctx)
	if s.updates > 0 {
		status.Revision++
	}
	return status, err
}
