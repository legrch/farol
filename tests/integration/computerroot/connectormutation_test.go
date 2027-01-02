package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	mutationrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// This aggregate joins existing real owners with injected storage, endpoint and
// native effects. It does not launch a backend or qualify a writable MCP route.
// The mutation family's former boot names, kept for these tests.
type connectorMutationUnsettled = mutationsvc.Unsettled

func connectorMutationWireResult(slot *connectorSlot, call, operation, workspace, path string, input mutation.Operation, out *mutation.ConnectorOutcome) (*wire.ComputerConnectorMutationResponse, error) {
	result, err := mutationrpc.MutationResult(sessioncap.PortOf(slot, nil), call, operation, workspace, path, input, out)
	if err != nil {
		return nil, err
	}
	var spelled wire.ComputerConnectorMutationResponse
	data, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(result)
	if err == nil {
		err = json.Unmarshal(data, &spelled)
	}
	return &spelled, err
}

func connectorMutationFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *chatMutationJournal, *chatMutationNative, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, journal, native, in := unopenedConnectorMutationFixture(t)
	connectorEndpointOf(t, s).open(t, s, "open", in)
	return s, access, journal, native, in
}

func unopenedConnectorMutationFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *chatMutationJournal, *chatMutationNative, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, _, _, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	in.Publication = s.root.approve(access.approval)
	deps, journal, native := chatMutationDependencies()
	var err error
	s.root.mutations, err = settingsMutations(s.root, deps)
	if err != nil {
		t.Fatal(err)
	}
	return s, access, journal, native, in
}

func connectorWriteFixture() mutationsvc.ConnectorCommand {
	return mutationsvc.ConnectorCommand{
		WorkspaceID: "work",
		Operation: mutation.Write{
			RelativePath: "note.md",
			Content:      "new",
		},
	}
}

// reconnectMutationFixture closes the endpoint's current slot and opens the
// next one, returning the reopen's wire result.
func reconnectMutationFixture(t *testing.T, s *computerConnector, in wire.ComputerConnectorOpen) *wire.ComputerConnectorOpened {
	t.Helper()
	endpoint := connectorEndpointOf(t, s)
	if _, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: endpoint.current(t).Endpoint.Binding}); err != nil {
		t.Fatal(err)
	}
	in.RuntimeId = "next-runtime"
	in.ConnectorGeneration = "9007199254740994"
	return endpoint.open(t, s, "reopen", in)
}

func TestConnectorMutationRootRetainsOneOriginalAcrossReconnect(t *testing.T) {
	s, access, journal, native, in := connectorMutationFixture(t)
	first, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "original", "original-call", connectorWriteFixture())
	if err != nil || first == nil || first.Phase != "completed" || first.Publication != "durable" || first.Origin.ConnectorGeneration != 9007199254740993 || first.Origin.CallID != "original-call" {
		t.Fatal("original mutation failed", first, err)
	}
	original, _ := ledgerRecord(s.mutations(), "original")
	if ledgerSize(s.mutations()) != 1 || original.Mutation.Unran() || journal.admits != 1 || journal.saves != 1 || native.calls != 1 {
		t.Fatal("not one shared attempt")
	}
	for i := 0; i < 2; i++ {
		out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "original", "new-call", connectorWriteFixture())
		if err == nil || out != nil || native.calls != 1 || journal.admits != 1 {
			t.Fatal("duplicate root attempt executed", out, err)
		}
	}
	access.clock.now = access.clock.now.Add(16 * time.Second)
	reopened := reconnectMutationFixture(t, s, in)
	out, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "original", mutationsvc.ConnectorObservation{
		WorkspaceID:  "work",
		RelativePath: "note.md",
	})
	if err != nil || out == nil || out.Origin != first.Origin || out.Receipt.AfterSHA256 != first.Receipt.AfterSHA256 || journal.admits != 1 || journal.saves != 1 || journal.loads != 0 || native.calls != 1 {
		t.Fatal("reconnect changed result, reloaded memory or executed", out, err)
	}
	if reopened.Endpoint.Binding.RuntimeId == out.Origin.RuntimeID || reopened.Execution.SessionId == out.Origin.SessionID {
		t.Fatal("fixture did not change current correlation")
	}
	if err := s.mutations().freezeForRetirement(); err != nil {
		t.Fatal("durable known result refused retirement", err)
	}
	if out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "after-freeze", "call", connectorWriteFixture()); err == nil || out != nil || native.calls != 1 {
		t.Fatal("retirement freeze permitted another effect", out, err)
	}
}

func TestConnectorMutationRootPreservesUncertaintyAfterClose(t *testing.T) {
	for _, fault := range []string{"admit-before", "admit-after", "save-before", "save-after", "pending"} {
		t.Run(fault, func(t *testing.T) {
			s, _, journal, native, in := connectorMutationFixture(t)
			switch fault {
			case "admit-before":
				journal.admitFault = "before"
			case "admit-after":
				journal.admitFault = "after"
			case "save-before":
				journal.saveFault = "before"
			case "save-after":
				journal.saveFault = "after"
			case "pending":
				native.after = func() {
					if err := s.mutations().freezeForRetirement(); err == nil {
						t.Fatal("pending connector mutation retired")
					}
				}
			}
			_, _ = s.mutate(context.Background(), connectorSlotHandle(t, s), "original", "call", connectorWriteFixture())
			reconnectMutationFixture(t, s, in)
			if ledgerSize(s.mutations()) != 1 {
				t.Fatal("connector close discarded mutation owner")
			}
			out, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "original", mutationsvc.ConnectorObservation{
				WorkspaceID:  "work",
				RelativePath: "note.md",
			})
			switch fault {
			case "admit-before", "admit-after":
				if err == nil || out != nil || native.calls != 0 {
					t.Fatal("uncertain admission upgraded or repeated", out, err)
				}
			case "save-before", "save-after":
				if err != nil || out == nil || out.Phase != "completed" || out.Publication != "memory_only" || native.calls != 1 {
					t.Fatal("uncertain publication upgraded or repeated", out, err)
				}
			}
			if journal.admits != 1 || journal.loads != 0 || s.mutations().freezeForRetirement() == nil {
				t.Fatal("uncertainty lost after close/observe")
			}
		})
	}
}

func TestConnectorMutationRootLateDisclosureCanObserveWithoutRenewal(t *testing.T) {
	s, access, journal, native, in := connectorMutationFixture(t)
	native.after = func() { access.clock.now = access.clock.now.Add(16 * time.Second) }
	out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "original", "call", connectorWriteFixture())
	if err == nil || out != nil || journal.saves != 1 || native.calls != 1 || ledgerSettled(s.mutations(), "original") {
		t.Fatal("late disclosure treated as completed delivery", out, err)
	}
	reconnectMutationFixture(t, s, in)
	out, err = s.observeMutation(context.Background(), connectorSlotHandle(t, s), "original", mutationsvc.ConnectorObservation{
		WorkspaceID:  "work",
		RelativePath: "note.md",
	})
	if err != nil || out == nil || out.Phase != "completed" || out.Publication != "durable" || out.Origin.RuntimeID != in.RuntimeId || journal.admits != 1 || journal.saves != 1 || journal.loads != 0 || native.calls != 1 {
		t.Fatal("retained result unavailable or repeated", out, err)
	}
	if err := s.mutations().freezeForRetirement(); err != nil {
		t.Fatal("known durable settlement not retained", err)
	}
}

func TestConnectorMutationRootSharesSettingsKeyAndRetirement(t *testing.T) {
	s, _, journal, native, in := connectorMutationFixture(t)
	edit := wire.ComputerSettingsEditRequest{
		Publication:    in.Publication,
		WorkspaceId:    "work",
		RelativePath:   "note.md",
		ExpectedSHA256: strings.Repeat("b", 64),
		Edits: []wire.ComputerTextEdit{{
			OldText: "old",
			NewText: "new",
		}},
	}
	if _, err := s.mutations().edit(context.Background(), "settings", edit); err != nil {
		t.Fatal(err)
	}
	if out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "settings", "call", connectorWriteFixture()); err == nil || out != nil || journal.admits != 1 || native.calls != 1 {
		t.Fatal("connector bypassed shared Settings operation key", out, err)
	}
	if _, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "connector", "call", connectorWriteFixture()); err != nil {
		t.Fatal(err)
	}
	if out, err := s.mutations().edit(context.Background(), "connector", edit); err == nil || out != nil || journal.admits != 2 || native.calls != 2 {
		t.Fatal("Settings bypassed shared connector operation key", out, err)
	}
	if out, err := s.mutations().observe(context.Background(), settingsRead("connector", edit)); err == nil || out != nil {
		t.Fatal("Settings observed connector as its own operation", out, err)
	}
	if out, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "settings", mutationsvc.ConnectorObservation{
		WorkspaceID:  "work",
		RelativePath: "note.md",
	}); err == nil || out != nil || journal.loads != 0 {
		t.Fatal("connector observed Settings as its own operation", out, err)
	}
	if ledgerSize(s.mutations()) != 2 || len(journal.records) != 2 || s.mutations().freezeForRetirement() != nil {
		t.Fatal("shared ledger did not retain both settled operations")
	}
}

func TestConnectorMutationRootRequiresQualifiedOwnerAndWriteScope(t *testing.T) {
	s, _, journal, native, _ := connectorMutationFixture(t)
	connectorSlotHandle(t, s).Attachment().Guard.Close()
	if out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "refused", "call", connectorWriteFixture()); err == nil || out != nil || journal.admits != 0 || native.calls != 0 || s.mutations().freezeForRetirement() != nil {
		t.Fatal("known pre-admission refusal had an effect or uncertain retirement", out, err)
	}
	readOnly, _, _, _, in := newConnectorFixture(t)
	deps, records, effects := chatMutationDependencies()
	connectorOpen(t, readOnly, "read-only-open", in)
	// Attaching a backend after admission cannot widen the original ceiling.
	readOnly.root.mutations, _ = settingsMutations(readOnly.root, deps)
	if out, err := readOnly.mutate(context.Background(), connectorSlotHandle(t, readOnly), "write", "call", connectorWriteFixture()); err == nil || out != nil || records.admits != 0 || effects.calls != 0 {
		t.Fatal("read-only ceiling widened", out, err)
	}
	foreign, foreignAccess, _, _, foreignInput := newConnectorFixture(t)
	foreign.root.mutations = readOnly.root.mutations
	if out, err := foreign.Open(context.Background(), "foreign-owner", foreignInput); err == nil || out != nil || foreignAccess.publications != 0 {
		t.Fatal("foreign mutation owner published", out, err)
	}
}

func TestConnectorMutationRootConcurrentDuplicateHasOneEffect(t *testing.T) {
	s, _, journal, native, _ := connectorMutationFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	native.after = func() { close(entered); <-release }
	done := make(chan error, 1)
	slot := connectorSlotHandle(t, s)
	go func() {
		_, err := s.mutate(context.Background(), slot, "original", "call", connectorWriteFixture())
		done <- err
	}()
	<-entered
	out, duplicateErr := s.mutate(context.Background(), connectorSlotHandle(t, s), "original", "second-call", connectorWriteFixture())
	pending, observeErr := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "original", mutationsvc.ConnectorObservation{
		WorkspaceID:  "work",
		RelativePath: "note.md",
	})
	admissions, effects, loads := journal.admits, native.calls, journal.loads
	close(release)
	err := <-done
	if err != nil || duplicateErr == nil || out != nil || observeErr == nil || pending != nil || admissions != 1 || effects != 1 || loads != 0 || journal.saves != 1 {
		t.Fatal("concurrent duplicate or pending observation crossed effect", err, duplicateErr, observeErr, admissions, effects, loads)
	}
}

type connectorColdLoadFixture struct {
	repoport.MutationJournal
	before func()
}

func (s *connectorColdLoadFixture) LoadMutation(ctx context.Context, id mutation.Identity) (*mutation.State, error) {
	if s.before != nil {
		before := s.before
		s.before = nil
		before()
	}
	return s.MutationJournal.LoadMutation(ctx, id)
}

func TestConnectorMutationRootColdReadReconcilesNewRetainedAttempt(t *testing.T) {
	for _, fault := range []string{"save-after", "admit-after", "completed"} {
		t.Run(fault, func(t *testing.T) {
			s, _, journal, native, _ := connectorMutationFixture(t)
			if fault == "save-after" {
				journal.saveFault = "after"
			} else if fault == "admit-after" {
				journal.admitFault = "after"
			}
			wrapped := &connectorColdLoadFixture{MutationJournal: journal}
			s.mutations().dependencies.Repository = wrapped
			// The cold observer has already selected an absent root entry. Complete
			// an actual root attempt before Load fetches its now-visible bytes.
			slot := connectorSlotHandle(t, s)
			wrapped.before = func() {
				_, _ = s.mutate(context.Background(), slot, "original", "call", connectorWriteFixture())
			}
			out, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "original", mutationsvc.ConnectorObservation{
				WorkspaceID:  "work",
				RelativePath: "note.md",
			})
			if fault == "admit-after" {
				if err == nil || out != nil || native.calls != 0 {
					t.Fatal("cold observer lost admission fence", out, err)
				}
			} else {
				publication := "durable"
				if fault == "save-after" {
					publication = "memory_only"
				}
				if err != nil || out == nil || out.Publication != publication || out.Phase != "completed" || native.calls != 1 {
					t.Fatal("cold observer upgraded retained publication", out, err)
				}
			}
			if journal.admits != 1 || journal.loads != 1 || (s.mutations().freezeForRetirement() == nil) != (fault == "completed") {
				t.Fatal("cold observation repeated work or changed retirement certainty")
			}
		})
	}
}

func TestConnectorMutationRootColdReadRefusesNewPendingOrSettingsAttempt(t *testing.T) {
	for _, pending := range []bool{false, true} {
		s, _, journal, native, in := connectorMutationFixture(t)
		wrapped := &connectorColdLoadFixture{MutationJournal: journal}
		s.mutations().dependencies.Repository = wrapped
		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		slot := connectorSlotHandle(t, s)
		wrapped.before = func() {
			if pending {
				native.after = func() { close(entered); <-release }
				go func() {
					_, err := s.mutate(context.Background(), slot, "original", "call", connectorWriteFixture())
					done <- err
				}()
				<-entered
			} else {
				_, err := s.mutations().edit(context.Background(), "original", wire.ComputerSettingsEditRequest{
					Publication:    in.Publication,
					WorkspaceId:    "work",
					RelativePath:   "note.md",
					ExpectedSHA256: strings.Repeat("b", 64),
					Edits: []wire.ComputerTextEdit{{
						OldText: "old",
						NewText: "new",
					}},
				})
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		out, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "original", mutationsvc.ConnectorObservation{
			WorkspaceID:  "work",
			RelativePath: "note.md",
		})
		if pending {
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		code := "COMPUTER_MUTATION_OPERATION_CONFLICT"
		if pending {
			code = "COMPUTER_MUTATION_IN_PROGRESS"
		}
		var classified *domain.AuthorityFailure
		if out != nil || !errors.As(err, &classified) || classified.Code != code || journal.admits != 1 || journal.loads != 1 || native.calls != 1 {
			t.Fatal("cold observation ignored a new ledger owner", out, err, code)
		}
	}
}

// A settled connector mutation leaves a full ledger for the next one and is
// then read from the journal. A ledger full of records which cannot leave
// refuses a fresh connector mutation as outcome-unknown in the operation store,
// before the operation ID is claimed and before any effect. That ceiling result
// is its own: it is not the Settings, process or scratch one and is not wrapped
// as unsettled.
func TestConnectorMutationLedgerCeilingIsUnknownBeforeClaim(t *testing.T) {
	s, _, journal, native, _ := connectorMutationFixture(t)
	fillSettledLedger(t, s.mutations(), 4095)
	last, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "last-mutation", "last-call", connectorWriteFixture())
	if err != nil || last == nil || last.Phase != "completed" {
		t.Fatal("mutation within the ceiling refused", last, err)
	}
	next, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "next-mutation", "next-call", connectorWriteFixture())
	if err != nil || next == nil || next.Phase != "completed" || ledgerSize(s.mutations()) != 4096 {
		t.Fatal("the settled mutation did not leave the full ledger", next, err)
	}
	seen, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "last-mutation",
		mutationsvc.ConnectorObservation{
			WorkspaceID:  last.WorkspaceID,
			RelativePath: last.RelativePath,
		})
	if err != nil || seen.Phase != "completed" || seen.Publication != "durable" {
		t.Fatal("the mutation which left was not read from the journal", seen, err)
	}
	// Fillers never leave: with one more in the place of the settled mutation
	// the ledger is full for good.
	endEdit(s.mutations(), "settled-filler-last", settled)
	if _, kept := ledgerRecord(s.mutations(), "next-mutation"); kept {
		t.Fatal("the last mutation did not leave for the filler")
	}
	claims, admits, calls := operationClaims(s.root), journal.admits, native.calls
	out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "over-ceiling", "over-call", connectorWriteFixture())
	var failure *domain.AuthorityFailure
	var unsettled *connectorMutationUnsettled
	if out != nil || !errors.As(err, &failure) || errors.As(err, &unsettled) ||
		*failure != (domain.AuthorityFailure{
			Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
			Source: "operation-store",
			Retry:  "never",
		}) {
		t.Fatal("full ledger did not return the connector mutation ceiling result", out, err)
	}
	if ledgerSize(s.mutations()) != 4096 || operationClaims(s.root) != claims || journal.admits != admits || native.calls != calls {
		t.Fatal("ceiling refusal recorded, claimed or reached an effect")
	}
	if err := s.root.claim("over-ceiling"); err != nil {
		t.Fatal("claim set refused a fresh ID beside a full ledger", err)
	}
}

// mutate and observeMutation drive one connector mutation through the
// mutation service, as the desktop methods do.
func (s *computerConnector) mutate(ctx context.Context, slot *connectorSlot, operation, call string, command mutationsvc.ConnectorCommand) (*mutation.ConnectorOutcome, error) {
	out, err := mutationsvc.For(s.Writes(), s.SlotPort(slot)).MutateWorkspace(ctx, mutationsvc.MutateWorkspaceCommand{
		OperationID: operation,
		CallID:      call,
		Request:     command,
	})
	if err != nil {
		return nil, err
	}
	return out.Response, nil
}

func (s *computerConnector) observeMutation(ctx context.Context, slot *connectorSlot, operation string, request mutationsvc.ConnectorObservation) (*mutation.ConnectorOutcome, error) {
	out, err := mutationsvc.For(s.Writes(), s.SlotPort(slot)).ObserveMutation(ctx, mutationsvc.ObserveMutationQuery{
		OperationID: operation,
		Request:     request,
	})
	if err != nil {
		return nil, err
	}
	return out.Response, nil
}
