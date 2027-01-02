package task_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/files"
	"github.com/legrch/farol/tests/support/mapping"
	rootstate "github.com/legrch/farol/tests/support/publication"
)

// Aggregate port doubles only: real Computer policy/leases and transport run,
// but no native Store, filesystem, Task/Chat journal or normal app is qualified.
type computerClockFixture struct {
	now time.Time
}

func (c *computerClockFixture) Now() time.Time { return c.now }

type computerWorkspaceFixture struct {
	files.Unasked
	calls int
	after func()
}

func (w *computerWorkspaceFixture) Read(context.Context, clientport.ReadRequest) (*clientport.ReadResponse, error) {
	w.calls++
	if w.after != nil {
		w.after()
	}
	return &clientport.ReadResponse{
		Text:             "test",
		Bytes:            4,
		SHA256:           strings.Repeat("a", 64),
		Physical:         testWitness,
		ApprovedPhysical: testWitness,
	}, nil
}

func (w *computerWorkspaceFixture) List(_ context.Context, in clientport.ListRequest) (*clientport.ListResponse, error) {
	w.calls++
	if w.after != nil {
		w.after()
	}
	return &clientport.ListResponse{Binding: &clientport.DirectoryBinding{
		RelativePath:     in.RelativePath,
		Root:             in.Workspace.Root,
		ApprovedRoot:     in.Workspace.ApprovedRoot,
		Physical:         testWitness,
		ApprovedPhysical: testWitness,
	}}, nil
}

// Preserve the same injected authority-change hook for discovery inspection.
func (w *computerWorkspaceFixture) Inspect(ctx context.Context, r clientport.ListRequest) (*clientport.DirectoryBinding, error) {
	out, err := w.List(ctx, r)
	if err != nil {
		return nil, err
	}
	return out.Binding, nil
}

func computerInvoke(t *testing.T, method envelope.Method, body any) *envelope.Outcome {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, err := method.Handle(context.Background(), envelope.Request{
		RequestID: "request",
		Body:      data,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out == nil {
		t.Fatal("missing outcome")
	}
	return out
}

// testWitness is the live root identity a port double reports for every
// open, so one operation's phases agree on a single physical tree.
var testWitness = workspace.Root{
	Path:   "/work",
	Device: "1",
	Inode:  "2",
}

// mutexHeld reports a hold. A probe that wins a lock releases it at once; it
// never holds a lock the code under test waits for.
func mutexHeld(m *sync.Mutex) bool {
	if m.TryLock() {
		m.Unlock()
		return false
	}
	return true
}

// writeHeld reports a write hold.
func writeHeld(m *sync.RWMutex) bool {
	if m.TryRLock() {
		m.RUnlock()
		return false
	}
	return true
}

func (w *computerWorkspaceFixture) Search(_ context.Context, in clientport.SearchRequest) (*clientport.SearchResponse, error) {
	w.calls++
	if w.after != nil {
		w.after()
	}
	return &clientport.SearchResponse{
		Binding: &clientport.DirectoryBinding{
			Root:         in.Workspace.Root,
			RelativePath: in.RelativePath,
			ApprovedRoot: in.Workspace.ApprovedRoot,
		},
		Matches: []workspace.Match{{
			Path: "note.md",
			Line: 1,
			Text: "match",
		}},
	}, nil
}

// taskSelection is the Task selection a publication record carries.
type taskSelection = publicationpeer.Selection

// rootState reads and sets the root publication state without its locks.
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

// task is the live record's Task selection, which tests may mutate.
func (s *ComputerIngress) task() *taskSelection { return s.known().Task.(*taskSelection) }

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
	_, err := root.operations.Claim(context.Background(), claimcap.ClaimCommand{OperationID: operation})
	if err != nil && root.revoked() {
		panic("a revoked root refuses every claim, so " + operation + " cannot be asked")
	}
	return err != nil
}

// operationClaims is how many IDs the root's claim function claimed.
func operationClaims(root *ComputerIngress) int { return len(root.claimLog.all()) }
