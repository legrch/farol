package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// ConnectorRecords is the settings document's owner as the connector key and
// the app verification use it. Every change is one turn of that owner.
type ConnectorRecords interface {
	// Current is the document, nil where the settings cannot be shown. It waits
	// for no turn.
	Current(context.Context) *document.Object
	// BeginCredential fences the connector before the key file is replaced. It
	// is done only where the answer really raised the fence.
	BeginCredential(context.Context, *connector.KeyBinding) connector.Recorded
	// CompleteCredential and ReleaseCredential settle that fence, only over the
	// durable document they were decided over.
	CompleteCredential(ctx context.Context, tunnelID string, generation, revision uint64) connector.Recorded
	ReleaseCredential(ctx context.Context, generation, revision uint64) connector.Recorded
	SaveCredential(context.Context, connector.Credential) connector.Recorded
	SaveTunnel(ctx context.Context, tunnelID string) connector.Recorded
	// MarkPending records the check as pending only if the document of its turn
	// still is the one the Send was claimed for; separate is nil for a first
	// check.
	MarkPending(ctx context.Context, scope connector.AppScope, separate *connector.SeparateScope) connector.Recorded
	ClearPending(context.Context, connector.PendingExpectation) connector.Recorded
	// Attach records the proof only if the document of its turn still selects the
	// proved folder and is what scope says; scope is nil where the caller has
	// none.
	Attach(ctx context.Context, proof connector.AttachmentProof, scope *connector.AppScope, at time.Time, admit func() bool) connector.Recorded
}

// ConnectorProcess is the connector process as a key change and an attachment
// ask about it. The context is the command's: what the caller alone knows about
// the process travels with its request.
type ConnectorProcess interface {
	Running(context.Context) bool
	// Unresolved reports an earlier process effect of unknown outcome.
	Unresolved(context.Context) bool
	// Absent proves that no client runs, not even one an earlier core left. It
	// may wait a bounded time for such a client's end.
	Absent(context.Context) bool
}

// VerificationProof is the answered challenge the running connector retains. A
// nil WorkspaceID states a catalogue proof, over no folder.
type VerificationProof struct {
	ChallengeSHA256     string
	WorkspaceID         *string
	BuildID             string
	ConnectorGeneration string
	ReceiptSHA256       string
}

// VerificationProofs is the connector verification's owner. Proof is nil where
// it retains no unambiguous one.
type VerificationProofs interface {
	Proof(context.Context) (*VerificationProof, error)
}
