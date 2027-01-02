package computerroot_test

import (
	"context"
	"strings"
	"testing"
	"time"

	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var connectorReadOrigin = mutation.ConnectorOrigin{
	Client:              identity.ChatGPT,
	BuildID:             "original-build",
	BackendGeneration:   "original-backend",
	RuntimeID:           "original-runtime",
	ConnectorGeneration: 9007199254740993,
	SessionID:           "original-session",
	TaskID:              "original-task",
	TaskEpoch:           1,
	ParticipantID:       "original-participant",
	TurnID:              "original-turn",
	CallID:              "original-call",
	Generation:          1,
	Operation:           mutation.WriteKind,
}

// Real connector/execution/read policy with injected journal, clock and endpoint.
// The journal holds one completed write that this root has no record of, so
// Observe reads it under a fresh READ lease. No filesystem, socket, process,
// application, provider or write effect is run.
func connectorMutationReaderFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *chatMutationJournal) {
	t.Helper()
	s, access, journal, _, _ := connectorMutationFixture(t)
	id := mutation.Identity{
		Scope:       mutation.ScopeConnector,
		OperationID: "original",
		OwnerID:     "owner",
		ProfileID:   "profile",
		ComputerID:  "computer",
	}
	prepared, err := mutation.NewPrepared(mutation.Binding{
		Identity:           id,
		WorkspaceID:        "work",
		RelativePath:       "note.md",
		ComputerGeneration: 1,
		Connector:          connectorReadOrigin,
		RequestDigest:      strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	completed, err := prepared.Complete(mutation.Receipt{
		Operation:    mutation.WriteKind,
		RelativePath: "note.md",
		Bytes:        3,
		AfterSHA256:  strings.Repeat("b", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	journal.records[id] = *completed
	return s, access, journal
}

func connectorObserve(t *testing.T, ctx context.Context, s *computerConnector, workspace, path string) (*mutationsvc.ObserveMutationResult, error) {
	t.Helper()
	return mutationsvc.For(s.Writes(), s.SlotPort(connectorSlotHandle(t, s))).ObserveMutation(ctx, mutationsvc.ObserveMutationQuery{OperationID: "original",
		Request: mutationsvc.ConnectorObservation{
			WorkspaceID:  workspace,
			RelativePath: path,
		}})
}

func TestConnectorMutationReadGuardUsesCurrentReadLease(t *testing.T) {
	s, access, journal := connectorMutationReaderFixture(t)
	publications := access.publications
	if out, err := connectorObserve(t, context.Background(), s, "work", "note.md"); err != nil || out.Response == nil || journal.loads != 1 {
		t.Fatal("current read unavailable", err, journal.loads)
	}
	journal.afterLoad = func() { access.clock.now = access.clock.now.Add(16 * time.Second) }
	if out, err := connectorObserve(t, context.Background(), s, "work", "note.md"); err == nil || out != nil {
		t.Fatal("expired original read lease renewed", out, err)
	}
	journal.afterLoad = nil
	if out, err := connectorObserve(t, context.Background(), s, "work", "note.md"); err != nil || out.Response == nil || access.publications != publications {
		t.Fatal("fresh metadata read changed admission", err, access.publications)
	}
}

// Each change lands while the journal is read, after the lease was admitted.
func TestConnectorMutationReadGuardRefusesChangedScope(t *testing.T) {
	for _, stage := range []string{"workspace", "traversal", "withdrawn", "revoked", "excluded", "cancelled"} {
		t.Run(stage, func(t *testing.T) {
			s, access, journal := connectorMutationReaderFixture(t)
			workspace, path := "work", "note.md"
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch stage {
			case "workspace":
				workspace = "other"
			case "traversal":
				path = "../note.md"
			case "withdrawn":
				journal.afterLoad = connectorSlotHandle(t, s).Attachment().Guard.Close
			case "revoked":
				participant := connectorEndpointOf(t, s).opened(t).Execution.ParticipantID
				journal.afterLoad = func() { access.Grants.RevokeParticipant(participant) }
			case "excluded":
				journal.afterLoad = func() {
					access.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/disposable/note.md"}}
					access.PutApproval(access.approval)
				}
			case "cancelled":
				journal.afterLoad = cancel
			}
			out, err := connectorObserve(t, ctx, s, workspace, path)
			if err == nil || out != nil {
				t.Fatal("unauthorized metadata disclosed", out, err)
			}
		})
	}
	s, _, _, _, in := newConnectorFixture(t) // list-only ceiling
	deps, journal, _ := chatMutationDependencies()
	var err error
	if s.root.mutations, err = settingsMutations(s.root, deps); err != nil {
		t.Fatal(err)
	}
	connectorOpen(t, s, "open", in)
	if out, err := connectorObserve(t, context.Background(), s, "work", "note.md"); err == nil || out != nil || journal.loads != 0 {
		t.Fatal("list-only connector obtained metadata read", err)
	}
}

func TestConnectorMutationReadOriginalReceiptAndFinalWithdrawal(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		s, _, journal := connectorMutationReaderFixture(t)
		if withdraw {
			journal.afterLoad = connectorSlotHandle(t, s).Attachment().Guard.Close
		}
		out, err := connectorObserve(t, context.Background(), s, "work", "note.md")
		if journal.loads != 1 {
			t.Fatal("loaded another profile operation", journal.loads)
		}
		if withdraw {
			if err == nil || out != nil {
				t.Fatal("late withdrawal disclosed receipt", out, err)
			}
			continue
		}
		if err != nil || out == nil {
			t.Fatal(out, err)
		}
		got := out.Response
		if got == nil || got.Origin != connectorReadOrigin || got.ComputerGeneration != 1 || got.Phase != "completed" || got.Publication != "durable" {
			t.Fatal("original result changed to current correlation", got)
		}
	}
}
