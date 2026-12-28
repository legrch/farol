package policy

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Authority serves the approval of the saved settings for their one writer:
// the publication the desktop used to make from the document it wrote.
type Authority struct {
	Deactivate func(context.Context, string) (*wire.ComputerAuthorityDeactivateResponse, error)
	Publish    func(context.Context, string, authority.Approval, wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error)
	// Cut withdraws the root's fence in memory alone.
	Cut func(context.Context) error
	// Replace changes what the named publication carries beside its approval.
	Replace func(context.Context, connector.Publication, wire.ComputerAuthorityPublishRequest) (bool, error)
	NewID   func() (string, error)
	Now     func() time.Time

	mu     sync.Mutex
	served peer.Served
}

var _ peer.DocumentAuthority = (*Authority)(nil)

// Served is the last acknowledged publication.
func (a *Authority) Served() peer.Served {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.served.Kind == "" {
		return peer.Served{Kind: peer.ServedNone}
	}
	return a.served
}

func (a *Authority) serve(served peer.Served) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.served = served
}

// Amend has the publication that serves saved carry what was measured since. Its
// fence stays, so a connector bound to it stays bound. A write that moves what is
// served withdraws first, so the publication in force may be of an earlier
// revision, such as the one a connector started under, and still be the
// document's own.
func (a *Authority) Amend(ctx context.Context, saved *document.Object, measured *settings.Controls) (bool, error) {
	served := a.Served().Publication
	if served == nil {
		return false, nil
	}
	return a.Replace(ctx, *served, wire.ComputerAuthorityPublishRequest{TaskCurrentSettings: taskFacts(saved, a.Now(), measured)})
}

// Controls is one measurement on the wire, nil where there is none.
func Controls(measured *settings.Controls) *wire.TaskSourceControls {
	if measured == nil {
		return nil
	}
	controls := &wire.TaskSourceControls{ExecutableSha256: measured.ExecutableSHA256, Message: control(measured.Message), Interrupt: control(measured.Interrupt)}
	if measured.MessageLacking {
		controls.MessageLacking = &measured.MessageLacking
	}
	return controls
}

// Measured answers the last measurement that owner holds, for the owner of the
// tasks: nil before the first, and in a launch without that owner.
func Measured(owner *service.Service) func() *wire.TaskSourceControls {
	return func() *wire.TaskSourceControls {
		if owner == nil {
			return nil
		}
		held, err := owner.Held(context.Background(), service.HeldQuery{})
		if err != nil {
			return nil
		}
		return Controls(held.Controls)
	}
}

func control(proven *settings.Control) *wire.TaskSourceControl {
	if proven == nil {
		return nil
	}
	return &wire.TaskSourceControl{Kind: proven.Kind, Protocol: proven.Protocol, BaseSchemaSha256: proven.BaseSchemaSHA256, SchemaSha256: proven.SchemaSHA256}
}

// taskFacts is what a publication of saved says beside its approval.
func taskFacts(saved *document.Object, now time.Time, measured *settings.Controls) *wire.TaskCurrentSourceFacts {
	return &wire.TaskCurrentSourceFacts{
		Snapshot:  string(document.Compact(settings.TaskFacts(saved))),
		NowMillis: envelope.Decimal(uint64(now.UnixMilli())),
		Controls:  Controls(measured),
	}
}

var errNoCut = errors.New("policy: no engine hold")

// Hold stops serving without the protected store: none is shown served, and the
// root's fence is withdrawn.
func (a *Authority) Hold(ctx context.Context) error {
	a.serve(peer.Served{Kind: peer.ServedNone})
	if a.Cut == nil {
		return errNoCut
	}
	return a.Cut(ctx)
}

// Withdraw stops serving the current approval under its own operation.
func (a *Authority) Withdraw(ctx context.Context) (peer.DocumentPublisher, error) {
	a.serve(peer.Served{Kind: peer.ServedNone})
	operation, err := a.NewID()
	if err != nil {
		return nil, err
	}
	receipt, err := a.Deactivate(ctx, operation)
	if err != nil {
		return nil, err
	}
	return publication{authority: a, receipt: *receipt}, nil
}

type publication struct {
	authority *Authority
	receipt   wire.ComputerAuthorityDeactivateResponse
}

// Publish serves the approval of the document read back. Folders that are saved
// and not yet verified are no explicit empty selection: nothing is published.
// Nothing is published either for more folders or excluded paths than an
// approval holds, which an earlier version could save: asking to serve them
// would end as unknown.
func (p publication) Publish(ctx context.Context, saved *document.Object, measured *settings.Controls) (bool, error) {
	now := p.authority.Now()
	derived, err := settings.Publishable(saved, now)
	if err != nil || derived.Unbound || len(derived.Approval.Workspaces) > authority.ApprovedWorkspaces ||
		len(derived.Approval.ExcludedPaths) > authority.ApprovedExclusions {
		return false, err
	}
	operation, err := p.authority.NewID()
	if err != nil {
		return false, err
	}
	renewable := true
	published, err := p.authority.Publish(ctx, operation, derived.Approval, wire.ComputerAuthorityPublishRequest{
		Fence: p.receipt.Fence, ExpectedStoreRevision: p.receipt.StoreRevision,
		SettingsRevision:      envelope.Decimal(saved.Count("revision")),
		RenewableOwnerConsent: &renewable,
		TaskCurrentSettings:   taskFacts(saved, now, measured),
	})
	if err != nil {
		return false, err
	}
	served := peer.Served{Kind: peer.ServedEmpty, Publication: &connector.Publication{
		Fence: published.Fence, StoreRevision: published.StoreRevision, SettingsRevision: published.SettingsRevision,
		Generation: published.Generation, ApprovalDigest: published.ApprovalDigest, PublishOperationID: published.PublishOperationId}}
	if len(derived.Approval.Workspaces) > 0 {
		served.Kind = peer.ServedGranted
	}
	p.authority.serve(served)
	return true, nil
}
