package policy

import (
	"context"
	"sync"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/settings"
	"github.com/legrch/farol/transport/desktop"
)

// Served is what the publication of the saved settings currently serves: none,
// an explicit empty approval, or one that grants folders.
type Served struct {
	Kind        string
	Publication *wire.ComputerAuthorityPublication
}

const (
	servedNone    = "none"
	servedEmpty   = "empty"
	servedGranted = "granted"
)

// Authority serves the approval of the saved settings for their one writer:
// the publication the desktop used to make from the document it wrote.
type Authority struct {
	Deactivate func(context.Context, string) (*wire.ComputerAuthorityDeactivateResponse, error)
	Publish    func(context.Context, string, authority.Approval, wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error)
	NewID      func() (string, error)
	Now        func() time.Time

	mu     sync.Mutex
	served Served
}

var _ peer.DocumentAuthority = (*Authority)(nil)

// Served is the last acknowledged publication.
func (a *Authority) Served() Served {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.served.Kind == "" {
		return Served{Kind: servedNone}
	}
	return a.served
}

func (a *Authority) serve(served Served) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.served = served
}

// Withdraw stops serving the current approval under its own operation.
func (a *Authority) Withdraw(ctx context.Context) (peer.DocumentPublisher, error) {
	a.serve(Served{Kind: servedNone})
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
func (p publication) Publish(ctx context.Context, saved *document.Object) error {
	now := p.authority.Now()
	derived, err := settings.Publishable(saved, now)
	if err != nil || derived.Unbound {
		return err
	}
	operation, err := p.authority.NewID()
	if err != nil {
		return err
	}
	renewable := true
	published, err := p.authority.Publish(ctx, operation, derived.Approval, wire.ComputerAuthorityPublishRequest{
		Fence: p.receipt.Fence, ExpectedStoreRevision: p.receipt.StoreRevision,
		SettingsRevision:      desktop.Decimal(saved.Count("revision")),
		RenewableOwnerConsent: &renewable,
		TaskCurrentSettings: &wire.TaskCurrentSourceFacts{
			Snapshot:  string(document.Compact(settings.TaskFacts(saved))),
			NowMillis: desktop.Decimal(uint64(now.UnixMilli())),
		},
	})
	if err != nil {
		return err
	}
	served := Served{Kind: servedEmpty, Publication: published}
	if len(derived.Approval.Workspaces) > 0 {
		served.Kind = servedGranted
	}
	p.authority.serve(served)
	return nil
}
