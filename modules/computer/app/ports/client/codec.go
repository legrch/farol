package client

import (
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/connector"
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
