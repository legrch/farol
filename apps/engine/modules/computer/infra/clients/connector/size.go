package connector

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Size is the encoded length of details.
func (AuditCodec) Size(details process.AuditDetails) (int, error) {
	encoded, err := json.Marshal(auditRecord(details))
	return len(encoded), err
}
