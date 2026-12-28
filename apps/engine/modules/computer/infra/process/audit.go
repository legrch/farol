package process

import (
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/m-mizutani/masq"
)

// NewScalarFilter masks the complete scalar when a supported credential shape
// matches. It does not claim to recognize arbitrary secrets or personal data.
func NewScalarFilter() func(string) (string, error) {
	filter := masq.New(
		masq.WithRegex(regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{20,}\b`)),
		masq.WithRegex(regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`)),
		masq.WithRegex(regexp.MustCompile(`\bAKIA[A-Z0-9]{16}\b`)),
	)
	return func(value string) (string, error) {
		result := filter(nil, slog.String("value", value))
		if result.Key != "value" || result.Value.Kind() != slog.KindString {
			return "", errors.New("audit_filter_invalid")
		}
		return result.Value.String(), nil
	}
}

// AuditCodec owns the encoded form of the audit details this adapter sends;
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

func auditRecord(details client.AuditDetails) auditDetails {
	return auditDetails{Command: auditExcerpt(details.Command), Stdout: auditExcerpt(details.Stdout), Stderr: auditExcerpt(details.Stderr)}
}

// Size is the encoded length of details.
func (AuditCodec) Size(details client.AuditDetails) (int, error) {
	encoded, err := json.Marshal(auditRecord(details))
	return len(encoded), err
}
