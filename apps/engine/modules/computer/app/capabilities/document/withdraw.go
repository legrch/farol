package document

import (
	"context"
	"errors"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

var errApprovalInvalid = errors.New("COMPUTER_APPROVAL_INPUT_INVALID")

// Withdraw stops serving the current approval under its own operation, once the
// admission under way has ended or has taken too long.
func (d *Capability) Withdraw(ctx context.Context) (peerport.DocumentPublisher, error) {
	d.serve(settings.Served{Kind: settings.ServedNone})
	operation, err := d.dependencies.NewID()
	if err != nil {
		return nil, err
	}
	withdrawal, err := d.dependencies.Root.DeactivateAfterAdmission(ctx, operation)
	if err != nil {
		return nil, err
	}
	return withdrawn{
		documents: d,
		fence:     strconv.FormatUint(withdrawal.Fence, 10),
		revision:  strconv.FormatUint(withdrawal.Revision, 10),
	}, nil
}

// withdrawn publishes over exactly the receipt of one withdrawal.
type withdrawn struct {
	documents *Capability
	fence     string
	revision  string
}

// Publish serves the approval of the document read back. Folders that are saved
// and not yet verified are no explicit empty selection: nothing is published.
// Nothing is published either for more folders or excluded paths than an
// approval holds, which an earlier version could save: asking to serve them
// would end as unknown.
func (w withdrawn) Publish(ctx context.Context, params peerport.PublishParams) (bool, error) {
	saved := params.Saved
	measured := params.Measured

	d := w.documents
	now := d.dependencies.Now()
	derived, err := settings.Publishable(saved, now)
	if err != nil || !derived.Publishable() {
		return false, err
	}
	operation, err := d.dependencies.NewID()
	if err != nil {
		return false, err
	}
	facts := documentFacts(saved, now, measured)
	published, err := d.dependencies.Root.Publish(ctx, capabilityport.DocumentPublishParams{
		Operation: operation,
		Prepare: func(ctx context.Context) (*publication.Prepared, error) {
			return d.prepare(ctx, w, derived.Approval, facts, strconv.FormatUint(saved.Count("revision"), 10))
		},
	})
	if err != nil {
		return false, err
	}
	served := settings.Served{
		Kind:        settings.ServedEmpty,
		Publication: &published,
	}
	if len(derived.Approval.Workspaces) > 0 {
		served.Kind = settings.ServedGranted
	}
	d.serve(served)
	if d.dependencies.Published != nil {
		d.dependencies.Published()
	}
	return true, nil
}

// prepare refuses the approval of another owner or Computer before the owner of
// the tasks is asked for it.
func (d *Capability) prepare(ctx context.Context, w withdrawn, approval authority.Approval, facts *peerport.DocumentFacts, revision string) (*publication.Prepared, error) {
	identity := d.dependencies.Root.Identity()
	if approval.OwnerID != identity.OwnerID || approval.ComputerID != identity.ComputerID {
		return nil, errApprovalInvalid
	}
	carried, err := d.dependencies.Tasks.Carry(ctx, peerport.CarryParams{
		Facts:    facts,
		Approval: approval,
	})
	if err != nil {
		return nil, err
	}
	return &publication.Prepared{
		Approval:         approval,
		Task:             carried,
		Fence:            w.fence,
		ExpectedRevision: w.revision,
		SettingsRevision: revision,
		Renewable:        true,
	}, nil
}
