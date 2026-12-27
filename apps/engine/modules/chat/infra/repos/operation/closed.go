package operation

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// InspectOffline judges the bytes of a present shared journal or flat attempt.
// The caller must establish absence and safe filesystem custody separately.
func InspectOffline(raw []byte, attempt string, allowSettled bool) (bool, error) {
	journal := operation.Journal{Attempt: attempt}
	if len(raw) > operation.RecordBytes || !journal.Valid() {
		return false, repo.ErrOperationCorrupt
	}
	record, err := decode(raw)
	if err != nil {
		return false, err
	}
	if !journal.Holds(record.ID, record.Kind) {
		return false, repo.ErrOperationCorrupt
	}
	return operation.OfflineDrained(record, journal.Deep(), allowSettled), nil
}
