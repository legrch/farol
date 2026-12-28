package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Evidence is the operations log as the support report reads it.
type Evidence struct{ Log *Service }

var _ peer.EvidenceLog = Evidence{}

// Retained is the retained log under labels, without writer's stored counts.
func (e Evidence) Retained(ctx context.Context, writer string, labels []audit.Label) (audit.Read, error) {
	result, err := e.Log.Retained(ctx, RetainedQuery{Writer: writer, Labels: labels})
	if err != nil {
		return audit.Read{}, err
	}
	return result.Read, nil
}
