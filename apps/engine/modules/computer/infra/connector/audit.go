package connector

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// AuditCodec owns the encoded form of the audit details a process keeps;
// the application bounds one audit entry by its length.
type AuditCodec struct{}

type auditExcerpt struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Text   string `json:"text,omitempty"`
}

type auditDetails struct {
	Command auditExcerpt `json:"command"`
	Stdout  auditExcerpt `json:"stdout"`
	Stderr  auditExcerpt `json:"stderr"`
}

func auditRecord(details process.AuditDetails) auditDetails {
	return auditDetails{Command: auditExcerpt(details.Command), Stdout: auditExcerpt(details.Stdout), Stderr: auditExcerpt(details.Stderr)}
}

// Size is the encoded length of details.
func (AuditCodec) Size(details process.AuditDetails) (int, error) {
	encoded, err := json.Marshal(auditRecord(details))
	return len(encoded), err
}
