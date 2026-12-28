package evidence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	audit "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	log "github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Log reads the operations log from its owner.
type Log struct{ Service *audit.Service }

var _ peer.EvidenceLog = Log{}

// Retained is the retained log under labels, without writer's stored counts.
func (l Log) Retained(ctx context.Context, writer string, labels []log.Label) (repo.AuditRead, error) {
	result, err := l.Service.Retained(ctx, audit.RetainedQuery{Writer: writer, Labels: labels})
	if err != nil {
		return repo.AuditRead{}, err
	}
	return result.Read, nil
}
