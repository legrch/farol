package connector

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// EncodeLaunch is the original launch file: one JSON line of the opened
// report under its lifecycle root.
func (Codec) EncodeLaunch(opened connector.Opened, lifecycleRoot string) ([]byte, error) {
	data, err := json.Marshal(struct {
		Schema        string                       `json:"schema"`
		Opened        wire.ComputerConnectorOpened `json:"opened"`
		LifecycleRoot string                       `json:"lifecycleRoot"`
	}{launchSchema, OpenedToWire(opened), lifecycleRoot})
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
