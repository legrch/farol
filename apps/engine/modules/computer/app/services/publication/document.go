package publication

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

var errApprovalInvalid = errors.New("COMPUTER_APPROVAL_INPUT_INVALID")

// DocumentDependencies are what the publications of the settings document need
// beside their root. Gate is a lock of their own, under which nothing is called.
// Tasks derives what a publication carries for the owner of the tasks.
type DocumentDependencies struct {
	Root      *Service
	Gate      Gate
	Tasks     peer.DocumentCarrier
	Published func()
	NewID     func() (string, error)
	Now       func() time.Time
}

// Documents serves the approval of the saved settings for their one writer.
type Documents struct {
	DocumentDependencies
	// served is guarded by Gate.
	served settings.Served
}

var _ peer.DocumentAuthority = (*Documents)(nil)

// NewDocuments serves nothing until the first publication.
func NewDocuments(d DocumentDependencies) *Documents {
	return &Documents{DocumentDependencies: d, served: settings.Served{Kind: settings.ServedNone}}
}

// Served is the last acknowledged publication.
func (d *Documents) Served() settings.Served {
	d.Gate.Lock()
	defer d.Gate.Unlock()
	return d.served
}

func (d *Documents) serve(served settings.Served) {
	d.Gate.Lock()
	defer d.Gate.Unlock()
	d.served = served
}

// Hold stops serving without the protected store: none is shown served, and the
// root's fence is withdrawn in memory alone.
func (d *Documents) Hold(ctx context.Context) error {
	d.serve(settings.Served{Kind: settings.ServedNone})
	_, err := d.Root.Withdraw(ctx, WithdrawCommand{})
	return err
}

// Amend has the publication that serves saved carry what was measured since. Its
// fence stays, so a connector bound to it stays bound. A write that moves what is
// served withdraws first, so the publication in force may be of an earlier
// revision, such as the one a connector started under, and still be the
// document's own.
func (d *Documents) Amend(ctx context.Context, saved *document.Object, measured *settings.Controls) (bool, error) {
	served := d.Served().Publication
	if served == nil {
		return false, nil
	}
	facts := documentFacts(saved, d.Now(), measured)
	amendment := Amendment{Root: d.Root, Select: func(ctx context.Context, approval authority.Approval) (any, error) {
		return d.Tasks.Carry(ctx, facts, approval)
	}}
	out, err := amendment.Amend(ctx, AmendCommand{Publication: *served})
	if err != nil {
		return false, err
	}
	if out.Amended && d.Published != nil {
		d.Published()
	}
	return out.Amended, nil
}

// Withdraw stops serving the current approval under its own operation, once the
// admission under way has ended or has taken too long.
func (d *Documents) Withdraw(ctx context.Context) (peer.DocumentPublisher, error) {
	d.serve(settings.Served{Kind: settings.ServedNone})
	operation, err := d.NewID()
	if err != nil {
		return nil, err
	}
	out, err := d.Root.DeactivateAfterAdmission(ctx, DeactivateAfterAdmissionCommand{OperationID: operation})
	if err != nil {
		return nil, err
	}
	return withdrawn{documents: d, fence: strconv.FormatUint(out.Fence, 10), revision: strconv.FormatUint(out.StoreRevision, 10)}, nil
}

// withdrawn publishes over exactly the receipt of one withdrawal.
type withdrawn struct {
	documents       *Documents
	fence, revision string
}

// Publish serves the approval of the document read back. Folders that are saved
// and not yet verified are no explicit empty selection: nothing is published.
// Nothing is published either for more folders or excluded paths than an
// approval holds, which an earlier version could save: asking to serve them
// would end as unknown.
func (w withdrawn) Publish(ctx context.Context, saved *document.Object, measured *settings.Controls) (bool, error) {
	d := w.documents
	now := d.Now()
	derived, err := settings.Publishable(saved, now)
	if err != nil || derived.Unbound || len(derived.Approval.Workspaces) > authority.ApprovedWorkspaces ||
		len(derived.Approval.ExcludedPaths) > authority.ApprovedExclusions {
		return false, err
	}
	operation, err := d.NewID()
	if err != nil {
		return false, err
	}
	facts := documentFacts(saved, now, measured)
	publisher := Publisher{Root: d.Root, Prepare: func(ctx context.Context) (*Prepared, error) {
		return d.prepare(ctx, w, derived.Approval, facts, strconv.FormatUint(saved.Count("revision"), 10))
	}}
	out, err := publisher.Publish(ctx, PublishCommand{OperationID: operation})
	if err != nil {
		return false, err
	}
	served := settings.Served{Kind: settings.ServedEmpty, Publication: &out.Publication}
	if len(derived.Approval.Workspaces) > 0 {
		served.Kind = settings.ServedGranted
	}
	d.serve(served)
	if d.Published != nil {
		d.Published()
	}
	return true, nil
}

// prepare refuses the approval of another owner or Computer before the owner of
// the tasks is asked for it.
func (d *Documents) prepare(ctx context.Context, w withdrawn, approval authority.Approval, facts *peer.DocumentFacts, revision string) (*Prepared, error) {
	identity := d.Root.identity()
	if approval.OwnerID != identity.OwnerID || approval.ComputerID != identity.ComputerID {
		return nil, errApprovalInvalid
	}
	carried, err := d.Tasks.Carry(ctx, facts, approval)
	if err != nil {
		return nil, err
	}
	return &Prepared{Approval: approval, Task: carried, Fence: w.fence, ExpectedRevision: w.revision, SettingsRevision: revision, Renewable: true}, nil
}

// documentFacts is what a publication of saved says beside its approval.
func documentFacts(saved *document.Object, now time.Time, measured *settings.Controls) *peer.DocumentFacts {
	return &peer.DocumentFacts{Snapshot: document.Compact(settings.TaskFacts(saved)), NowMillis: now.UnixMilli(), Controls: measured}
}
