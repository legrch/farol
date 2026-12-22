package container

// CPU aggregate: real Chat ownership, Computer policy/lease, mutation service,
// independent contracts and fingerprinting. Journals/filesystem are explicit
// injected doubles; no native root, file publication or live browser is tested.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatct "github.com/legrch/farol/modules/chat/contracts/admission"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	turndesktop "github.com/legrch/farol/modules/chat/desktop/turn"
	computercapability "github.com/legrch/farol/modules/computer/app/ports/capability"
	computerrepo "github.com/legrch/farol/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/modules/computer/app/ports/store"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	relaydesktop "github.com/legrch/farol/modules/computer/desktop/relay"
	"github.com/legrch/farol/modules/computer/domain/authority"
	mutation "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	relaypeer "github.com/legrch/farol/modules/computer/infra/peer/relay"
)

// computerMutationDependencies is the write owners a test composes over.
type computerMutationDependencies = computercapability.RelayMutations

type chatMutationJournal struct {
	records               map[mutation.Identity]mutation.State
	admits, saves, loads  int
	admitFault, saveFault string
	beforeAdmit           func()
}

func (j *chatMutationJournal) Admit(_ context.Context, input *mutation.State) (computerrepo.MutationAdmission, error) {
	j.admits++
	if j.beforeAdmit != nil {
		j.beforeAdmit()
	}
	if j.admitFault == "before" {
		return computerrepo.MutationAdmission{}, errors.New("controlled uncertain admit")
	}
	key := input.Binding().Identity
	if old, ok := j.records[key]; ok {
		copy := old.Clone()
		return computerrepo.MutationAdmission{Status: computerrepo.MutationExisting, Record: &copy}, nil
	}
	j.records[key] = input.Clone()
	if j.admitFault == "after" {
		return computerrepo.MutationAdmission{}, errors.New("controlled lost admit ACK")
	}
	copy := input.Clone()
	status := computerrepo.MutationAdmitted
	if j.admitFault == "existing" {
		status = computerrepo.MutationExisting
	}
	return computerrepo.MutationAdmission{Status: status, Record: &copy}, nil
}
func (j *chatMutationJournal) Save(_ context.Context, input *mutation.State) error {
	j.saves++
	if j.saveFault == "before" {
		return errors.New("controlled uncertain Save")
	}
	key := input.Binding().Identity
	old, ok := j.records[key]
	if !ok {
		return errors.New("missing controlled intent")
	}
	next, err := old.Apply(*input)
	if err != nil {
		return err
	}
	j.records[key] = next.Clone()
	if j.saveFault == "after" {
		return errors.New("controlled lost Save ACK")
	}
	return nil
}
func (j *chatMutationJournal) Load(_ context.Context, key mutation.Identity) (*mutation.State, error) {
	j.loads++
	old, ok := j.records[key]
	if !ok {
		return nil, nil
	}
	copy := old.Clone()
	return &copy, nil
}

type chatMutationNative struct {
	calls int
	after func()
	seen  computerstore.MutationRequest
}

func (n *chatMutationNative) Mutate(ctx context.Context, input computerstore.MutationRequest) (*computerstore.MutationReceipt, error) {
	n.calls++
	n.seen = input
	if input.BeforePublish == nil {
		return nil, errors.New("missing original lease check")
	}
	if err := input.BeforePublish(ctx); err != nil {
		return nil, err
	}
	receipt := &computerstore.MutationReceipt{Operation: string(input.Operation.Kind()), RelativePath: input.Operation.Path()}
	var text string
	switch value := input.Operation.(type) {
	case mutation.Write:
		receipt.BeforeSHA256 = value.ExpectedSHA256
		text = value.Content
	case mutation.Edit:
		hash := value.ExpectedSHA256
		receipt.BeforeSHA256 = &hash
		receipt.Replacements = uint32(len(value.Edits))
		for _, edit := range value.Edits {
			text += edit.NewText
		}
	case mutation.Remove:
		hash := value.ExpectedSHA256
		receipt.BeforeSHA256 = &hash
		if n.after != nil {
			n.after()
		}
		return receipt, nil
	default:
		return nil, errors.New("unexpected controlled operation")
	}
	receipt.Bytes = uint64(len(text))
	digest := sha256.Sum256([]byte(text))
	receipt.AfterSHA256 = hex.EncodeToString(digest[:])
	if n.after != nil {
		n.after()
	}
	return receipt, nil
}
func chatMutationDependencies() (computerMutationDependencies, *chatMutationJournal, *chatMutationNative) {
	journal := &chatMutationJournal{records: map[mutation.Identity]mutation.State{}}
	native := &chatMutationNative{}
	return computerMutationDependencies{Repository: journal, Native: native, Digester: filesystem.Digester{}}, journal, native
}
func (f *chatComputerFixture) writableComputer(t *testing.T) (*ComputerIngress, *chatComputerStore, *computerWorkspaceFixture, *computerClockFixture) {
	t.Helper()
	ingress, store, read, clock := f.computer(t)
	// A deliberately write-approved fixture before the first attachment. Never
	// mutate the ceiling of a route already selected by the production join.
	store.approval.Workspaces[0].Access = authority.WriteAccess
	store.approval.Capabilities = append(store.approval.Capabilities, authority.Write)
	store.PutApproval(store.approval)
	ingress.known().Approval = store.approval.Clone()
	return ingress, store, read, clock
}
func chatMutationContext(t *testing.T, h turndesktop.Handle) conversation.ComputerContext {
	t.Helper()
	value, err := h.Conversation.ComputerContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return *value
}

// computerWriteIntent selects the write grant of a first attachment.
const computerWriteIntent = true

// joinedMutation is the composition tests' view of one mutation join.
type joinedMutation struct {
	operation *retainedMutation
	call      *conversation.ComputerCall
	route     computercapability.RelayRoute
	response  *mutationct.ExecuteResponse
}

// retainedMutation reads the contract responses of one retained attempt.
type retainedMutation struct {
	actual computercapability.RelayOperation
}

func (o *retainedMutation) execute(ctx context.Context) (*mutationct.ExecuteResponse, error) {
	return mutationResponse(o.actual.Execute(ctx))
}

func (o *retainedMutation) read(ctx context.Context) (*mutationct.ExecuteResponse, error) {
	return mutationResponse(o.actual.Read(ctx))
}

func mutationResponse(outcome computercapability.RelayOutcome, err error) (*mutationct.ExecuteResponse, error) {
	answered, _ := outcome.(relaydesktop.Outcome)
	return answered.Response, err
}

func (s *ComputerIngress) bindConversationIntent(ctx context.Context, operation string, binding conversation.Binding, current *chatct.Current, workspaces []string, write bool) (computercapability.RelayRoute, error) {
	return s.joins(computerMutationDependencies{}).Bind(ctx, operation, relayBinding(binding), relaypeer.NewAdmission(current, workspacect.StoreUnavailable), workspaces, write)
}

func (s *ComputerIngress) mutateConversationOnRoute(ctx context.Context, h *conversation.Handle, correlation conversation.ComputerContext, operation, callID, workspaceID string, input mutationct.Operation, dependencies computerMutationDependencies, route computercapability.RelayRoute) (*joinedMutation, error) {
	turn := relaypeer.NewTurn(correlation.Binding, h, workspacect.StoreUnavailable)
	request := computercapability.RelayInvocation{OperationID: operation, Binding: turn.Binding(), CallID: callID, WorkspaceID: workspaceID}
	attempt, recorded, err := s.joins(dependencies).Perform(ctx, turn, relaypeer.NewCorrelation(correlation), request, relaydesktop.NewMutation(input), route)
	if !recorded {
		return nil, err
	}
	joined := &joinedMutation{call: relaypeer.CallOf(attempt.Call), route: attempt.Route}
	if attempt.Operation != nil {
		joined.operation = &retainedMutation{attempt.Operation}
	}
	joined.response, _ = mutationResponse(attempt.Outcome, nil)
	return joined, err
}

func TestChatComputerMutationWriteAndEditRetainTurnAndSeparateReturn(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "mutable-chat", chatComputerInput(true))
	ingress, store, reads, _ := f.writableComputer(t)
	deps, journal, native := chatMutationDependencies()
	journal.beforeAdmit = func() {
		if f.count("request-computer") != journal.admits || store.admits != 1 {
			t.Error("mutation intent preceded Chat request or original authority")
		}
	}
	ctx := context.Background()
	correlation := chatMutationContext(t, h)
	first, err := ingress.mutateConversationOnRoute(ctx, h.Conversation, correlation, "write", "write-call", "work", mutationct.Write{RelativePath: "note.md", Content: "First text"}, deps, nil)
	if err != nil || first.response == nil || first.response.Phase != "completed" || first.response.Publication != "durable" || first.response.Receipt.Operation != "write" {
		t.Fatal(first, err)
	}
	if first.response.TurnID != h.Binding.TurnID || first.response.Generation != h.Binding.TurnGeneration || first.response.CallID != "write-call" {
		t.Fatal("crossed mutation correlation")
	}
	if native.calls != 1 || journal.admits != 1 || journal.saves != 1 || store.admits != 1 || reads.calls != 0 || f.count("resolve-computer") != 0 {
		t.Fatal("effect/return boundaries changed")
	}
	if _, err = first.operation.execute(ctx); err == nil {
		t.Fatal("same operation repeated execution")
	}
	read, err := first.operation.read(ctx)
	if err != nil || read.Receipt.AfterSHA256 != first.response.Receipt.AfterSHA256 || native.calls != 1 || journal.loads != 0 {
		t.Fatal("retained read redispatched", err)
	}
	if _, err = ingress.mutateConversationOnRoute(ctx, h.Conversation, correlation, "fresh-before-ack", "fresh-call", "work", mutationct.Write{RelativePath: "other.md", Content: "no"}, deps, first.route); err == nil {
		t.Fatal("unreturned call admitted another mutation")
	}
	if err = first.call.AcknowledgeReturn(ctx, &conversation.ComputerReturn{Context: correlation, CallID: "write-call", Returned: true}); err != nil {
		t.Fatal(err)
	}
	nextContext := chatMutationContext(t, h)
	edits := []mutationct.TextEdit{{OldText: "First", NewText: "Second"}}
	second, err := ingress.mutateConversationOnRoute(ctx, h.Conversation, nextContext, "edit", "edit-call", "work", mutationct.Edit{RelativePath: "note.md", ExpectedSHA256: read.Receipt.AfterSHA256, Edits: edits}, deps, first.route)
	if err != nil || second.response.Phase != "completed" || second.response.Receipt.Operation != "edit" || second.route != first.route {
		t.Fatal("same route edit", second, err)
	}
	edits[0].NewText = "changed after selection"
	if _, err = second.operation.read(ctx); err != nil {
		t.Fatal("caller alias changed retained input", err)
	}
	if err = second.call.AcknowledgeReturn(ctx, &conversation.ComputerReturn{Context: nextContext, CallID: "edit-call", Returned: true}); err != nil {
		t.Fatal(err)
	}
	_ = f.finish(t, h)
	if native.calls != 2 || journal.admits != 2 || journal.saves != 2 || store.admits != 1 || f.count("resolve-computer") != 2 || f.physical.sends != 1 {
		t.Fatal("write/edit caused readmission or duplicate Send")
	}
}
func TestChatComputerMutationReadCeilingCannotUpgrade(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "read-before-write", chatComputerInput(true))
	ingress, store, nativeRead, _ := f.writableComputer(t)
	ctx := context.Background()
	correlation := chatMutationContext(t, h)
	_, call, route, err := ingress.readConversationOnRoute(ctx, h.Conversation, correlation, "read", "read-call", "work", "note.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = call.AcknowledgeReturn(ctx, &conversation.ComputerReturn{Context: correlation, CallID: "read-call", Returned: true}); err != nil {
		t.Fatal(err)
	}
	deps, journal, native := chatMutationDependencies()
	joined, err := ingress.mutateConversationOnRoute(ctx, h.Conversation, chatMutationContext(t, h), "attempt-write", "write-call", "work", mutationct.Write{RelativePath: "note.md", Content: "no"}, deps, route)
	if err == nil || joined.route != route || native.calls != 0 || journal.admits != 0 || store.admits != 1 || nativeRead.calls != 1 {
		t.Fatal("old read route widened", err)
	}
}
func TestChatComputerMutationPublicationFaultsNeverReplay(t *testing.T) {
	for _, fault := range []string{"admit-before", "admit-after", "existing", "save-before", "save-after"} {
		t.Run(fault, func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "fault-chat", chatComputerInput(true))
			ingress, store, _, _ := f.writableComputer(t)
			deps, journal, native := chatMutationDependencies()
			switch fault {
			case "admit-before":
				journal.admitFault = "before"
			case "admit-after":
				journal.admitFault = "after"
			case "existing":
				journal.admitFault = "existing"
			case "save-before":
				journal.saveFault = "before"
			case "save-after":
				journal.saveFault = "after"
			}
			ctx := context.Background()
			correlation := chatMutationContext(t, h)
			joined, err := ingress.mutateConversationOnRoute(ctx, h.Conversation, correlation, "fault-write", "call", "work", mutationct.Write{RelativePath: "note.md", Content: "once"}, deps, nil)
			if joined == nil || joined.operation == nil {
				t.Fatal("lost retained owner", err)
			}
			if strings.HasPrefix(fault, "admit-") {
				if err == nil || native.calls != 0 || journal.saves != 0 {
					t.Fatal("uncertain intent dispatched", err)
				}
			} else if fault == "existing" {
				if err != nil || joined.response.Phase != "outcome_unknown" || native.calls != 0 || journal.saves != 0 {
					t.Fatal("existing Prepared became permission", err)
				}
				if _, err = joined.operation.read(ctx); err != nil || native.calls != 0 || journal.saves != 0 {
					t.Fatal("observation dispatched", err)
				}
			} else {
				if err != nil || joined.response.Phase != "completed" || joined.response.Publication != "memory_only" || native.calls != 1 || journal.saves != 1 {
					t.Fatal("lost terminal ACK lost known result", err)
				}
				result, err := joined.operation.read(ctx)
				if err != nil || result.Publication != "memory_only" || result.Receipt.AfterSHA256 != joined.response.Receipt.AfterSHA256 || journal.loads != 0 {
					t.Fatal("memory result replaced or promoted", err)
				}
			}
			if _, err = joined.operation.execute(ctx); err == nil {
				t.Fatal("repeated original execution")
			}
			if _, err = ingress.mutateConversationOnRoute(ctx, h.Conversation, correlation, "replacement", "replacement-call", "work", mutationct.Write{RelativePath: "other.md", Content: "no"}, deps, joined.route); err == nil {
				t.Fatal("uncertain/unreturned work replayed with a new key")
			}
			if store.admits != 1 || journal.admits != 1 || f.physical.sends != 1 || f.count("resolve-computer") != 0 {
				t.Fatal("fault changed one-shot ownership")
			}
		})
	}
}
func TestChatComputerMutationRetainedReadNeverRenewsLease(t *testing.T) {
	for _, reason := range []string{"expired", "revoked"} {
		t.Run(reason, func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "disclosure-chat", chatComputerInput(true))
			ingress, store, _, clock := f.writableComputer(t)
			deps, journal, native := chatMutationDependencies()
			native.after = func() {
				if reason == "expired" {
					clock.now = clock.now.Add(authority.OrdinaryExecutionLifetime)
				} else {
					store.RevokeParticipant(h.Binding.ParticipantID)
				}
			}
			joined, err := ingress.mutateConversationOnRoute(context.Background(), h.Conversation, chatMutationContext(t, h), "late-write", "call", "work", mutationct.Write{RelativePath: "note.md", Content: "once"}, deps, nil)
			if err == nil || joined.response != nil || native.calls != 1 || journal.saves != 1 {
				t.Fatal("late result disclosed", err)
			}
			if _, err = joined.operation.read(context.Background()); err == nil {
				t.Fatal("retained observation renewed original authority")
			}
			if native.calls != 1 || journal.admits != 1 || journal.saves != 1 || store.admits != 1 {
				t.Fatal("read renewed effect")
			}
		})
	}
}
func TestChatComputerMutationInvalidOrOversizeStopsBeforeIntent(t *testing.T) {
	for _, input := range []mutationct.Operation{nil, mutationct.Write{RelativePath: "../escape", Content: "no"}, mutationct.Write{RelativePath: "note.md", Content: strings.Repeat("x", 512*1024)}, mutationct.Edit{RelativePath: "note.md", ExpectedSHA256: "bad"}} {
		f := newChatComputerFixture(t)
		h := f.start(t, "invalid-chat", chatComputerInput(true))
		ingress, store, _, _ := f.writableComputer(t)
		deps, journal, native := chatMutationDependencies()
		if _, err := ingress.mutateConversationOnRoute(context.Background(), h.Conversation, chatMutationContext(t, h), "invalid-write", "call", "work", input, deps, nil); err == nil {
			t.Fatal("invalid input allowed")
		}
		if f.count("request-computer") != 0 || store.admits != 0 || journal.admits != 0 || native.calls != 0 {
			t.Fatal("invalid input made durable intent")
		}
	}
}

// Drop the receipt only after the fake workspace has checked its lease and
// performed the effect. A missing terminal save alone could leave a known result.
type lostMutationReceipt struct{ *chatMutationNative }

func (n lostMutationReceipt) Mutate(ctx context.Context, in computerstore.MutationRequest) (*computerstore.MutationReceipt, error) {
	if _, err := n.chatMutationNative.Mutate(ctx, in); err != nil {
		return nil, err
	}
	return nil, errors.New("controlled loss of workspace receipt")
}

// One operation ID through two Computer entry points, in both orders: with
// the first held between its claim and its effect ("claimed"), held inside
// its effect ("pending"), or finished with an unknown outcome
// ("after-unknown"). Exactly one effect starts, the other entry is refused by
// the one claim set, and a repeated replay stays refused without consuming a
// claim. Two claim sets would admit the second entry.
func TestChatComputerMutationSharesOperationClaimWithConnector(t *testing.T) {
	for _, first := range []string{"chat", "connector"} {
		second := map[string]string{"chat": "connector", "connector": "chat"}[first]
		for _, when := range []string{"claimed", "pending", "after-unknown"} {
			t.Run(first+"/"+when, func(t *testing.T) {
				checkSharedMutationClaim(t, first, second, when)
			})
		}
	}
}

// The Settings edit records its attempt in the ledger before it claims; Chat
// records none. Either way the shared claim set admits one of them.
func TestChatComputerMutationSharesOperationClaimWithSettings(t *testing.T) {
	for _, first := range []string{"chat", "settings"} {
		second := map[string]string{"chat": "settings", "settings": "chat"}[first]
		for _, when := range []string{"claimed", "pending", "after-unknown"} {
			t.Run(first+"/"+when, func(t *testing.T) {
				checkSharedMutationClaim(t, first, second, when)
			})
		}
	}
}

type sharedMutationResult struct {
	phase string
	err   error
}

func checkSharedMutationClaim(t *testing.T, first, second, when string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	f := newChatComputerFixture(t)
	h := f.start(t, "chat-turn", chatComputerInput(true))
	correlation := chatMutationContext(t, h)
	current, err := h.Conversation.Admission()
	if err != nil {
		t.Fatal(err)
	}
	// Attach Chat before Open advances the store revision. Both routes must
	// remain usable on one real root, with no reset of the claim set.
	s, access, _, _, in := newConnectorFixture(t)
	s.root.attachChat(t, f.service)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	s.root.known().Approval = access.approval.Clone()
	route, err := s.root.bindConversationIntent(ctx, "attach", correlation.Binding, current, []string{"work"}, computerWriteIntent)
	if err != nil {
		t.Fatal(err)
	}
	deps, journal, native := chatMutationDependencies()
	deps.Native = lostMutationReceipt{native}
	s.root.mutations, err = settingsMutations(s.root, deps)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(ctx, "open", in); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	chat := func() sharedMutationResult {
		joined, err := s.root.mutateConversationOnRoute(ctx, h.Conversation, correlation, "shared", "chat-call", "work", connectorWriteFixture().Operation, deps, route)
		if joined == nil || joined.call == nil {
			return sharedMutationResult{err: errors.New("Chat did not reach the Computer join")}
		}
		if joined.response == nil {
			return sharedMutationResult{err: err}
		}
		return sharedMutationResult{joined.response.Phase, err}
	}
	slot := connectorSlotHandle(t, s)
	connector := func() sharedMutationResult {
		out, err := s.mutate(ctx, slot, "shared", "connector-call", connectorWriteFixture())
		if out == nil {
			return sharedMutationResult{err: err}
		}
		return sharedMutationResult{out.Phase, err}
	}
	settings := func() sharedMutationResult {
		edit := wire.ComputerSettingsEditRequest{Publication: in.Publication, WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: strings.Repeat("b", 64), Edits: []wire.ComputerTextEdit{{OldText: "old", NewText: "new"}}}
		// The owner execution takes its deadline from the context; the
		// fixture clock is far past the bounded test context's wall deadline.
		out, err := s.mutations().edit(context.WithoutCancel(ctx), "shared", edit)
		if out == nil {
			return sharedMutationResult{err: err}
		}
		return sharedMutationResult{out.Phase, err}
	}
	entries := map[string]func() sharedMutationResult{"chat": chat, "connector": connector, "settings": settings}
	start, replay := entries[first], entries[second]
	var original, duplicate sharedMutationResult
	switch when {
	case "claimed":
		original, duplicate = replayAfterClaim(t, ctx, s.root, journal, native, start, replay)
	case "pending":
		original, duplicate = replayDuringMutation(t, ctx, native, start, replay)
	default:
		original = start()
		duplicate = replay()
	}
	if original.err != nil || original.phase != "outcome_unknown" {
		t.Fatal("missing uncertainty after lost receipt", original.phase, original.err)
	}
	refused := func(result sharedMutationResult) bool {
		var failure *workspacect.Failure
		return result.phase == "" && errors.As(result.err, &failure) && failure.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" && failure.Source == "authority-store" && failure.Retry == "never"
	}
	if !refused(duplicate) {
		t.Fatal("other entry did not refuse the shared claim", duplicate.phase, duplicate.err)
	}
	if journal.admits != 1 || native.calls != 1 || journal.saves != 1 {
		t.Fatal("cross-entry replay reached mutation storage or execution", journal.admits, native.calls, journal.saves)
	}
	// The unknown outcome stays refused through the other entry: no claim is
	// consumed and nothing reaches storage or execution.
	// A ledger entry now refuses at its own record, before the claim set;
	// Chat refuses the begun call before the Computer join.
	claims := operationClaims(s.root)
	again := replay()
	var failure *mutationct.Failure
	switch {
	case again.phase != "" || again.err == nil:
		t.Fatal("repeated replay was not refused", again.phase, again.err)
	case second == "settings" && again.err.Error() != "settings_mutation_attempt_consumed",
		second == "connector" && (!errors.As(again.err, &failure) || *failure != (mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"})):
		t.Fatal("repeated replay was not refused by its ledger record", again.err)
	}
	if operationClaims(s.root) != claims || journal.admits != 1 || native.calls != 1 || journal.saves != 1 {
		t.Fatal("repeated replay consumed a claim or reached an effect", operationClaims(s.root)-claims, journal.admits, native.calls, journal.saves)
	}
	// A refused ledger entry inserted its record before its claim and keeps it
	// settled with the claim's refusal and no owner.
	if second != "chat" {
		record, ok := ledgerRecord(s.mutations(), "shared")
		if !ok || record.Pending || !record.Settled || record.Observer != nil || record.Mutation.Service() != nil || record.Failure != duplicate.err || record.ConnectorScope != (second == "connector") {
			t.Fatalf("refused ledger entry left the wrong record %#v", record)
		}
	}
}

// replayAfterClaim holds the first entry after its claim and before its
// effect, at the mutation journal's admission, and runs the replay there.
func replayAfterClaim(t *testing.T, ctx context.Context, root *ComputerIngress, journal *chatMutationJournal, native *chatMutationNative, start, replay func() sharedMutationResult) (sharedMutationResult, sharedMutationResult) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	journal.beforeAdmit = func() {
		journal.beforeAdmit = nil
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	done := make(chan sharedMutationResult, 1)
	go func() { done <- start() }()
	select {
	case <-entered:
		if !operationClaimed(root, "shared") || native.calls != 0 {
			close(release)
			<-done
			t.Fatal("first entry was not held between its claim and its effect")
		}
		duplicate := replay()
		calls := native.calls
		close(release)
		original := <-done
		if ctx.Err() != nil || calls != 0 {
			t.Fatal("duplicate waited for the original or started an effect", ctx.Err(), calls)
		}
		return original, duplicate
	case early := <-done:
		t.Fatal("first entry never reached its effect", early.phase, early.err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return sharedMutationResult{}, sharedMutationResult{}
}

func replayDuringMutation(t *testing.T, ctx context.Context, native *chatMutationNative, start, replay func() sharedMutationResult) (sharedMutationResult, sharedMutationResult) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	native.after = func() {
		native.after = nil
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	done := make(chan sharedMutationResult, 1)
	go func() { done <- start() }()
	select {
	case <-entered:
		duplicate := replay()
		close(release)
		original := <-done
		if ctx.Err() != nil {
			t.Fatal("duplicate waited for the original receipt", ctx.Err())
		}
		return original, duplicate
	case early := <-done:
		t.Fatal("first entry never reached the workspace", early.phase, early.err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return sharedMutationResult{}, sharedMutationResult{}
}

func TestChatComputerMutationNeedsInitialWriteApproval(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "no-write-chat", chatComputerInput(true))
	ingress, store, _, _ := f.computer(t)
	deps, journal, native := chatMutationDependencies()
	if _, err := ingress.mutateConversationOnRoute(context.Background(), h.Conversation, chatMutationContext(t, h), "not-approved", "call", "work", mutationct.Write{RelativePath: "note.md", Content: "no"}, deps, nil); err == nil {
		t.Fatal("read approval became write permission")
	}
	if store.admits != 0 || journal.admits != 0 || native.calls != 0 {
		t.Fatal("unapproved write touched Computer")
	}
}

// A relayed mutation writes or edits the path its call named. Anything else is
// refused before Chat records a request or Computer admits one.
func TestChatComputerRelayedMutationKeepsTheNamedPath(t *testing.T) {
	hash := strings.Repeat("e", 64)
	for name, action := range map[string]mutationct.Operation{
		"removal":       mutationct.Remove{RelativePath: "note.md", ExpectedSHA256: hash},
		"crossed write": mutationct.Write{RelativePath: "other.md", Content: "no"},
		"crossed edit":  mutationct.Edit{RelativePath: "other.md", ExpectedSHA256: hash, Edits: []mutationct.TextEdit{{OldText: "a", NewText: "b"}}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "named-path", chatComputerInput(true))
			ingress, store, read, _ := f.writableComputer(t)
			deps, journal, native := chatMutationDependencies()
			relay, err := chatComputerMutationIngress(f.ingress, ingress, deps)
			if err != nil {
				t.Fatal(err)
			}
			out, err := relay.Mutate(context.Background(), "named-write", chatComputerWireInput(h), action)
			var failure *mutationct.Failure
			if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_INVALID_REQUEST" {
				t.Fatal("unnamed mutation accepted", out, err)
			}
			if f.count("request-computer") != 0 || store.admits != 0 || journal.admits != 0 || native.calls != 0 || read.calls != 0 || relayFixture(relay).Turns() != 0 {
				t.Fatal("unnamed mutation reached an owner", store.admits, journal.admits, native.calls)
			}
		})
	}
}
