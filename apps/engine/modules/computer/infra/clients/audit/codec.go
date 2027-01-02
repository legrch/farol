// Package audit writes the details that the audit log keeps of a process, and
// measures them.
package audit

import "github.com/legrch/farol/apps/engine/modules/computer/domain/process"

// Codec owns the encoded form of the details of a process. The application
// bounds one entry of the log by its length.
type Codec struct{}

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
	return auditDetails{
		Command: auditExcerpt(details.Command),
		Stdout:  auditExcerpt(details.Stdout),
		Stderr:  auditExcerpt(details.Stderr),
	}
}
