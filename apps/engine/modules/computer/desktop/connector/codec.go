package connector

import (
	"encoding/json"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// Codec is the host-edge shapes of an Open. LifecycleRoot reports whether a
// lifecycle root is a valid profile path, a rule composition owns.
type Codec struct{ LifecycleRoot func(string) bool }

// ValidLifecycleRoot applies the composed profile path rule.
func (c Codec) ValidLifecycleRoot(path string) bool { return c.LifecycleRoot(path) }

// ValidEndpoint reports whether the endpoint passes the wire schema.
func (Codec) ValidEndpoint(endpoint domain.Endpoint) bool {
	return desktop.ValidateValue("ComputerConnectorEndpoint", EndpointToWire(endpoint)) == nil
}

// ValidOpened reports whether the opened report passes the wire schema.
func (Codec) ValidOpened(opened domain.Opened) bool {
	return desktop.ValidateValue("ComputerConnectorOpened", OpenedToWire(opened)) == nil
}

// EncodeLaunch is the original launch file: one JSON line of the opened
// report under its lifecycle root and challenge.
func (Codec) EncodeLaunch(opened domain.Opened, lifecycleRoot, challenge string) ([]byte, error) {
	data, err := json.Marshal(struct {
		Schema          string                       `json:"schema"`
		Opened          wire.ComputerConnectorOpened `json:"opened"`
		LifecycleRoot   string                       `json:"lifecycleRoot"`
		ChallengeSHA256 string                       `json:"challengeSha256"`
	}{"farol-go-connector/1", OpenedToWire(opened), lifecycleRoot, challenge})
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
