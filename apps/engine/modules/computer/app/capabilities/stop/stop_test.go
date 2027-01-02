package stop

import (
	"context"
	"strings"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

const stopTestParent = "11111111-1111-4111-8111-111111111111"
const stopTestBoot = "22222222-2222-4222-8222-222222222222"
const stopTestEffect = "33333333-3333-4333-8333-333333333333"

type originalStopRepository struct {
	ledger   journal.StopLedger
	begins   int
	advances int
	unknown  bool
}

func (r *originalStopRepository) BeginStop(_ context.Context, req journal.StopRequest) (journal.StopEntry, bool, error) {
	r.begins++
	if r.unknown {
		return journal.StopEntry{}, false, domain.ErrStopUnknown
	}
	next, first, err := r.ledger.Begin(req)
	if err != nil {
		return journal.StopEntry{}, false, err
	}
	r.ledger = next
	entry, _ := next.Find(req.OperationID)
	return entry, first, nil
}
func (r *originalStopRepository) AdvanceStop(_ context.Context, id string, next journal.StopEntry) error {
	r.advances++
	if r.unknown {
		return domain.ErrStopUnknown
	}
	updated, err := r.ledger.Update(id, next)
	if err == nil {
		r.ledger = updated
	}
	return err
}
func (r *originalStopRepository) ObserveOriginalStop(_ context.Context, id string) (journal.StopEntry, error) {
	entry, ok := r.ledger.Find(id)
	if !ok {
		return journal.StopEntry{}, domain.ErrStopRefused
	}
	return entry, nil
}
func (r *originalStopRepository) ObserveStopLedger(context.Context) (journal.StopLedger, error) {
	return r.ledger.Clone(), nil
}
func (r *originalStopRepository) ForgetReleasedStop(context.Context) error { return nil }

type originalStopBoot struct{}

func (originalStopBoot) Current(context.Context) (string, error) { return stopTestBoot, nil }

type originalStopConnector struct {
	verifyCalls int
	verified    bool
}

func (c *originalStopConnector) CurrentStopBinding(context.Context) (capabilityport.StopConnectorBinding, error) {
	return capabilityport.StopConnectorBinding{
		BuildID:             strings.Repeat("a", 64),
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: "5",
	}, nil
}
func (c *originalStopConnector) VerifyOriginalClose(_ context.Context, p capabilityport.OriginalClose) error {
	c.verifyCalls++
	if !c.verified || p.ParentID != stopTestParent || p.OperationID != "44444444-4444-4444-8444-444444444444" ||
		p.ReceiptDigest != strings.Repeat("f", 64) || p.BackendGeneration != "backend" || p.RuntimeID != "runtime" {
		return domain.ErrStopRefused
	}
	return nil
}
func originalStopSelection() journal.StopRequest {
	return journal.StopRequest{
		OperationID:         stopTestParent,
		RequestDigest:       strings.Repeat("b", 64),
		CommandDigest:       strings.Repeat("c", 64),
		CommandKind:         "computer.update-access",
		Purpose:             "workspace-change",
		WorkspaceID:         "workspace",
		Root:                "/Users/example/approved",
		ConsentDigest:       strings.Repeat("d", 64),
		ExpectedRevision:    "3",
		ComputerGeneration:  "4",
		ConnectorGeneration: "5",
		SettingsDigest:      strings.Repeat("e", 64),
		StopEffectID:        stopTestEffect,
		SettingsEffectID:    "55555555-5555-4555-8555-555555555555",
		CleanupEffectID:     "66666666-6666-4666-8666-666666666666",
	}
}
func originalStopService() (*Capability, *originalStopRepository, *originalStopConnector) {
	r := &originalStopRepository{ledger: journal.StopLedger{Entries: []journal.StopEntry{}}}
	c := &originalStopConnector{verified: true}
	owner := New(r, originalStopBoot{}, c, Scope{
		ProfileID:         "profile",
		OwnerID:           "owner",
		ComputerID:        "computer",
		BackendGeneration: "backend",
		HostLifetimeID:    "host",
	})
	return owner, r, c
}
