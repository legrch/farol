package folder

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
)

const (
	profile  = "00000000-0000-4000-8000-0000000000dd"
	computer = "00000000-0000-4000-8000-0000000000cc"
	edited   = "00000000-0000-4000-8000-0000000000ee"
)

type clock struct{}

func (clock) Now() time.Time { return time.UnixMilli(1791100800000) }

// pended is the delivery owner's store and outcomes in memory.
type pended struct {
	snapshot delivery.Snapshot
	out      *delivery.Outcome
	sent     []delivery.EditInput
}

func (p *pended) Load(context.Context) (delivery.Snapshot, error) { return p.snapshot, nil }
func (p *pended) CompareAndSet(_ context.Context, c delivery.Change) (delivery.SaveResult, error) {
	p.snapshot.Revision++
	p.snapshot.Pending = c.Next
	p.snapshot.VerificationInvalidated = p.snapshot.VerificationInvalidated || c.InvalidateVerification
	readback := p.snapshot
	return delivery.SaveResult{Publication: delivery.Committed, Readback: &readback}, nil
}
func (p *pended) Execute(_ context.Context, s delivery.Selection, r delivery.EditInput) (*delivery.Outcome, error) {
	p.sent = append(p.sent, r)
	before := r.Operation.ExpectedSHA256
	p.out = &delivery.Outcome{OperationID: s.OperationID, WorkspaceID: r.WorkspaceID, ComputerGeneration: s.ComputerGeneration,
		Phase: "completed", Publication: "durable", Receipt: &delivery.EffectReceipt{Operation: "edit",
			RelativePath: r.Operation.RelativePath, Bytes: 12, Replacements: 1, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}
	return p.out, nil
}
func (p *pended) Observe(context.Context, delivery.Selection, delivery.Observation) (*delivery.Outcome, error) {
	return p.out, nil
}

func edits(t *testing.T) (Edits, *pended) {
	t.Helper()
	port := &pended{snapshot: delivery.Snapshot{Revision: 1,
		Current: delivery.Identity{ProfileID: profile, OwnerID: "owner", ComputerID: computer, Generation: 7}}}
	made := 0
	owner, err := delivery.NewDelivery(delivery.DeliveryDependencies{
		Identity: delivery.Identity{ProfileID: profile, OwnerID: "owner", ComputerID: computer},
		Gate:     &sync.Mutex{}, ServiceGate: &sync.Mutex{}, Store: port, Outcomes: port, Clock: clock{},
		NewID: func() (string, error) { made++; return "receipt-" + strconv.Itoa(made), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return Edits{Delivery: owner, Publication: func(_ context.Context, generation uint64) (connector.Publication, error) {
		return connector.Publication{Fence: "2", StoreRevision: "3", SettingsRevision: "4",
			Generation: strconv.FormatUint(generation, 10), ApprovalDigest: "digest", PublishOperationID: "publish"}, nil
	}}, port
}

func TestAnEditIsSentOnceOfferedAndAcknowledged(t *testing.T) {
	ctx := context.Background()
	e, port := edits(t)
	edit := capability.FolderEdit{OperationID: edited, Generation: 7, WorkspaceID: folderA, RelativePath: "a.txt",
		BeforeSHA256: strings.Repeat("a", 64), OldText: "old", NewText: "new"}
	offered, err := e.Apply(ctx, edit)
	if err != nil {
		t.Fatal(err)
	}
	if offered.Phase != "completed" || offered.Retention != "durable" || offered.Written == nil || offered.Written.Bytes != 12 ||
		offered.Receipt.ID == "" || len(port.sent) != 1 || port.sent[0].Operation.Edits[0] != (delivery.TextEdit{OldText: "old", NewText: "new"}) {
		t.Fatalf("%+v", offered)
	}
	observed, err := e.Observe(ctx, offered.Receipt.Pending)
	if err != nil || observed.Receipt != offered.Receipt || len(port.sent) != 1 {
		t.Fatal(observed, err)
	}
	if err := e.Acknowledge(ctx, offered.Receipt); err != nil || port.snapshot.Pending != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(ctx, edit); err == nil || len(port.sent) != 1 {
		t.Fatal("the edit was sent again")
	}
}

func TestAnUncomposedOwnerTakesNoEdit(t *testing.T) {
	ctx := context.Background()
	var e Edits
	_, applied := e.Apply(ctx, capability.FolderEdit{})
	_, observed := e.Observe(ctx, capability.FolderPending{})
	if e.Ready(ctx) == nil || applied == nil || observed == nil || e.Acknowledge(ctx, capability.FolderReceipt{}) == nil {
		t.Fatal("an absent owner was used")
	}
}
