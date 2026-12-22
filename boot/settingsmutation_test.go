package boot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	stageinfra "github.com/legrch/farol/modules/computer/infra/stage"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/domain/authority"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// settingsMutationOperation is the data of one ledger record, which only the
// test seam reaches.
type settingsMutationOperation = operationsvc.Fields[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt]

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

// Methods is the two owner routes over this ingress; production serves neither.
func (s *SettingsMutationIngress) Methods() map[string]desktop.Method {
	return settingsdesktop.Mutation{Edit: s.edit, Read: s.observe}.Methods()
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
	if n.calls != 1 || j.admits != 1 || j.saves != 1 || store.admits != 0 || s.computer.chat != nil || len(s.computer.tasks) != 0 || len(s.computer.turns) != 0 {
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
			reader, err = settingsMutationIngress(s.computer, s.dependencies)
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
func TestSettingsMutationClosedWireAndActualServer(t *testing.T) {
	s, store, j, n, in := settingsEditFixture(t)
	now := time.Now().Truncate(time.Millisecond)
	s.computer.clock.(*computerClockFixture).now = now
	store.approval.ExpiresAt = now.Add(time.Hour)
	s.computer.known().Approval.ExpiresAt = store.approval.ExpiresAt
	p := taskWireTestConnectMethods(t, s.Methods(), s.computer.peer)
	out := taskWireTestData[wire.ComputerSettingsMutationResponse](t, p.call("computer.settings.edit", "op", chatComputerWireJSON(t, in)), "ComputerSettingsMutationResponse")
	if out.Phase != "completed" || out.OperationId != "op" {
		t.Fatal("wire effect result crossed")
	}
	observed := taskWireTestData[wire.ComputerSettingsMutationResponse](t, p.call("computer.settings.mutation.read", "", chatComputerWireJSON(t, settingsRead("op", in))), "ComputerSettingsMutationResponse")
	if observed.Receipt.AfterSHA256 != out.Receipt.AfterSHA256 || n.calls != 1 || j.saves != 1 {
		t.Fatal("wire observer repeated effect")
	}
	for _, r := range []desktop.Request{
		{RequestID: "no-op", Body: []byte(chatComputerWireJSON(t, in))},
		{RequestID: "unknown-field", OperationID: "unknown-field", Body: []byte(strings.TrimSuffix(chatComputerWireJSON(t, in), "}") + `,"ownerId":"other"}`)},
		{RequestID: "empty", OperationID: "empty", Body: []byte(`{}`)},
	} {
		result, err := s.Methods()["computer.settings.edit"].Handle(context.Background(), r)
		if err != nil || result == nil || result.Status != "refused" {
			t.Fatal("open wire accepted")
		}
	}
	raw, _ := json.Marshal(settingsRead("op", in))
	result, err := s.Methods()["computer.settings.mutation.read"].Handle(context.Background(), desktop.Request{RequestID: "effect-read", OperationID: "effect-read", Body: raw})
	if err != nil || result.Status != "refused" || n.calls != 1 || j.admits != 1 || j.saves != 1 {
		t.Fatal("observer minted permission")
	}
}

type settingsHeldMutation struct {
	entered, release chan struct{}
	effects          int
}

func (n *settingsHeldMutation) Mutate(ctx context.Context, r computerport.MutationRequest) (*computerport.MutationReceipt, error) {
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
func TestSettingsMutationWireWithdrawsWhileNativeGuardWaits(t *testing.T) {
	s, store, j, _, in := settingsEditFixture(t)
	now := time.Now().Truncate(time.Millisecond)
	s.computer.clock.(*computerClockFixture).now = now
	store.approval.ExpiresAt = now.Add(time.Hour)
	s.computer.known().Approval.ExpiresAt = store.approval.ExpiresAt
	held := &settingsHeldMutation{entered: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-held.release:
		default:
			close(held.release)
		}
	}()
	s.dependencies.native = held
	methods := s.computer.Methods()
	for name, method := range s.Methods() {
		methods[name] = method
	}
	p := taskWireTestConnectMethods(t, methods, s.computer.peer)
	// Labels name the frames; each takes the connection's next sequence.
	frame := func(_, method, operation string, body any) []byte {
		p.sequence++
		id := wireTestID(p.sequence)
		raw, _ := json.Marshal(body)
		v, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: wire.Call{Context: &p.scope, OperationId: taskWireOptional(operation), Body: raw}})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if err := ipc.WriteFrame(p.in, frame("held-edit", "computer.settings.edit", "op", in)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-held.entered:
	case <-time.After(time.Second):
		t.Fatal("mutation never reached controlled native")
	}
	type result struct {
		raw []byte
		err error
	}
	ack := make(chan result, 1)
	go func() {
		if err := ipc.WriteFrame(p.in, frame("withdraw", "computer.authority.deactivate", "withdraw", wire.Empty{})); err != nil {
			ack <- result{err: err}
			return
		}
		raw, err := ipc.ReadFrame(p.out)
		ack <- result{raw, err}
	}()
	select {
	case got := <-ack:
		var response wire.Response
		if got.err != nil || json.Unmarshal(got.raw, &response) != nil || response.Id == nil || *response.Id != wireTestID(3) || response.Result == nil || response.Result.Status != "ok" {
			t.Fatalf("withdrawal blocked %#v %v", response, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("withdrawal waited behind native mutation")
	}
	close(held.release)
	raw, err := ipc.ReadFrame(p.out)
	if err != nil {
		t.Fatal(err)
	}
	var response wire.Response
	if json.Unmarshal(raw, &response) != nil || response.Result == nil || response.Result.Status == "ok" {
		t.Fatal("late mutation disclosed success")
	}
	out, err := s.observe(context.Background(), settingsRead("op", in))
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
	return root
}

// rootState reads and sets the root publication state without its locks, as
// tests read its fields before it moved to the publication service.
func (s *ComputerIngress) rootState() publication.Fixture { return publication.FixtureOf(s.root) }

// withRenewalCurrent runs inspect while scope is current, as a refresh does.
func (s *ComputerIngress) withRenewalCurrent(ctx context.Context, scope *publication.Renewal, inspect func() error) error {
	return s.rootState().WithRenewalCurrent(ctx, scope, inspect)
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
	root := s.computer
	if root == nil {
		root = withClaims(&ComputerIngress{})
	}
	if err := settingsLedger(s, root); err != nil {
		panic(err)
	}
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

// The two mutation routes keep their closed bounds, and only classified
// failures become outcomes: a consumed attempt stays a method error.
func TestSettingsMutationRoutesBoundsAndUnclassifiedFailures(t *testing.T) {
	s, _, j, n, in := settingsEditFixture(t)
	methods := s.Methods()
	if len(methods) != 2 || !methods["computer.settings.edit"].Concurrent || !methods["computer.settings.mutation.read"].Concurrent {
		t.Fatal("method set", methods)
	}
	body := []byte(chatComputerWireJSON(t, in))
	read := []byte(chatComputerWireJSON(t, settingsRead("op", in)))
	refused := func(name, method, operation string, raw []byte) {
		t.Helper()
		out, err := methods[method].Handle(context.Background(), desktop.Request{OperationID: operation, Body: raw})
		if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatalf("%s: %+v %v", name, out, err)
		}
	}
	refused("oversized", "computer.settings.edit", "op", append(append([]byte{}, body...), []byte(strings.Repeat(" ", 512*1024))...))
	refused("duplicate", "computer.settings.edit", "op", append([]byte(`{"workspaceId":"work",`), body[1:]...))
	refused("duplicate-read", "computer.settings.mutation.read", "", append([]byte(`{"workspaceId":"work",`), read[1:]...))
	refused("empty-read", "computer.settings.mutation.read", "", []byte(`{}`))
	if n.calls != 0 || j.admits != 0 {
		t.Fatal("refused request reached the engine")
	}
	out, err := methods["computer.settings.edit"].Handle(context.Background(), desktop.Request{OperationID: "op", Body: body})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	out, err = methods["computer.settings.edit"].Handle(context.Background(), desktop.Request{OperationID: "op", Body: body})
	if out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" {
		t.Fatal("unclassified failure was mapped", out, err)
	}
	if n.calls != 1 {
		t.Fatal("replayed effect")
	}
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
