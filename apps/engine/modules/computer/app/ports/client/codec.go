package client

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ConnectorCodec owns the host-edge shapes of an Open: whether a lifecycle
// root is a valid profile path, whether an endpoint or the opened report
// passes the wire schema, and the exact bytes of the original launch file.
type ConnectorCodec interface {
	ValidLifecycleRoot(string) bool
	ValidEndpoint(connector.Endpoint) bool
	EncodeLaunch(opened connector.Opened, lifecycleRoot, challenge string) ([]byte, error)
	ValidOpened(connector.Opened) bool
}

// PublicationCodec owns the bytes of a publication receipt. ApprovalDigest
// is the receipt's digest of one published approval.
type PublicationCodec interface {
	ApprovalDigest(authority.Approval) (string, error)
}

// AuditExcerpt is one filtered field of a process audit.
type AuditExcerpt struct{ State, Reason, Text string }

// AuditDetails are the filtered command and streams of one finished process.
type AuditDetails struct{ Command, Stdout, Stderr AuditExcerpt }

// AuditCodec owns the bytes of audit details. Size is their encoded length,
// which bounds one audit entry.
type AuditCodec interface {
	Size(AuditDetails) (int, error)
}

// Shapes knows the closed forms of the desktop wire by name.
type Shapes interface {
	// Valid says whether a JSON value has the named form.
	Valid(name string, raw []byte) bool
}
