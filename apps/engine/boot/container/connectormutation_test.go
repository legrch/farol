package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	mutation "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/files"
)

func connectorMutationFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *chatMutationJournal, *chatMutationNative, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, _, endpoint, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	s.root.known().Approval = access.approval.Clone()
	deps, journal, native := chatMutationDependencies()
	var err error
	s.root.mutations, err = SettingsMutations(s.root.held, s.root.root, s.root.operations, deps)
	if err != nil {
		t.Fatal(err)
	}
	endpoint.open(t, s, "open", in)
	return s, access, journal, native, in
}

func connectorWriteFixture() mutationct.ConnectorRequest {
	return mutationct.ConnectorRequest{WorkspaceID: "work", Operation: mutationct.Write{RelativePath: "note.md", Content: "new"}}
}

// mutate and observeMutation drive one connector mutation through the
// mutation service, as the desktop methods and the self-test steps do.
func (s *computerConnector) mutate(ctx context.Context, slot *connectorrpc.Slot, operation, call string, request mutationct.ConnectorRequest) (*mutationct.ConnectorResponse, error) {
	var command mutationsvc.ConnectorCommand
	mutationct.FillConnectorCommand(&command, request)
	return mutationct.ConnectorMutate(mutationsvc.For(s.Edits().Connector(), s.SlotPort(slot)).Mutate(ctx, mutationsvc.MutateCommand{OperationID: operation, CallID: call,
		Request: command}))
}

// computerMutationDependencies is the write owners a test composes over.
type computerMutationDependencies = computercapability.MutationOwners

// unservedJournal holds what a journal double does not serve, one level below
// what it does.
type unservedJournal struct{ computerrepo.MutationJournal }

// emptyProcessJournal is a working journal that holds no process: it reserves
// and publishes none, and has none to read.
type emptyProcessJournal struct{}

func (emptyProcessJournal) ConnectorProcessReservation(processdomain.ConnectorScope) (computerrepo.ProcessReservation, error) {
	return nil, errors.New("no reservation")
}

func (emptyProcessJournal) PublishProcessTerminal(context.Context, processdomain.Completion) (string, error) {
	return "", errors.New("no publication")
}

func (emptyProcessJournal) LoadProcessTerminal(context.Context, mutation.Identity) (*processdomain.Completion, error) {
	return nil, nil
}

func (emptyProcessJournal) LoadProcessOutput(context.Context, mutation.Identity, string, []processdomain.OutputChunk) ([][]byte, error) {
	return nil, errors.New("no such output")
}

type chatMutationJournal struct {
	// The self-test's records are no part of this double.
	unservedJournal
	emptyProcessJournal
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
	files.Unasked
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
	return computerMutationDependencies{Repository: journal, Native: native, Scratch: native, Digester: filesystem.Digester{}}, journal, native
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

// One operation ID claims one effect of the root, whoever asks for it. The ID of
// a connector or a Settings mutation stays claimed while the mutation is held
// between its claim and its effect ("claimed"), inside its effect ("pending") and
// after an unknown outcome ("after-unknown"): a publication, an admission or
// any other effect that claims the same ID is refused and starts nothing.
func TestAMutationHoldsItsOperationClaimAgainstEveryOtherEffect(t *testing.T) {
	for _, entry := range []string{"connector", "settings"} {
		for _, when := range []string{"claimed", "pending", "after-unknown"} {
			t.Run(entry+"/"+when, func(t *testing.T) {
				f := newSharedClaimFixture(t)
				claim := func() sharedMutationResult { return sharedMutationResult{err: f.root.claim("shared")} }
				var original, duplicate sharedMutationResult
				switch when {
				case "claimed":
					original, duplicate = replayAfterClaim(t, f.ctx, f.root, f.journal, f.native, f.entries[entry], claim)
				case "pending":
					original, duplicate = replayDuringMutation(t, f.ctx, f.native, f.entries[entry], claim)
				default:
					original = f.entries[entry]()
					duplicate = claim()
				}
				if original.err != nil || original.phase != "outcome_unknown" {
					t.Fatal("missing uncertainty after lost receipt", original.phase, original.err)
				}
				claims := operationClaims(f.root)
				for _, refused := range []sharedMutationResult{duplicate, claim()} {
					if !refused.claimed() {
						t.Fatal("another effect claimed the ID of a mutation", refused.err)
					}
				}
				if operationClaims(f.root) != claims || f.journal.admits != 1 || f.native.calls != 1 || f.journal.saves != 1 {
					t.Fatal("a refused claim moved the mutation", operationClaims(f.root)-claims, f.journal.admits, f.native.calls, f.journal.saves)
				}
			})
		}
	}
}

// sharedClaimFixture is one real root whose connector and Settings mutations use
// the operation ID "shared", over a workspace that loses every receipt.
type sharedClaimFixture struct {
	ctx     context.Context
	root    *ComputerIngress
	journal *chatMutationJournal
	native  *chatMutationNative
	entries map[string]func() sharedMutationResult
}

type sharedMutationResult struct {
	phase string
	err   error
}

// claimed reports the refusal of an operation ID that is already claimed.
func (r sharedMutationResult) claimed() bool {
	var failure *workspacect.Failure
	return r.phase == "" && errors.As(r.err, &failure) && failure.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" && failure.Source == "authority-store" && failure.Retry == "never"
}

func newSharedClaimFixture(t *testing.T) sharedClaimFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	s, access, _, _, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	s.root.known().Approval = access.approval.Clone()
	deps, journal, native := chatMutationDependencies()
	deps.Native = lostMutationReceipt{native}
	var err error
	s.root.mutations, err = SettingsMutations(s.root.held, s.root.root, s.root.operations, deps)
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
	return sharedClaimFixture{ctx: ctx, root: s.root, journal: journal, native: native,
		entries: map[string]func() sharedMutationResult{"connector": connector, "settings": settings}}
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
