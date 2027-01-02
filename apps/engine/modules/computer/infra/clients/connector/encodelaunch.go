package connector

import (
	"encoding/json"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// EncodeLaunch is the original launch file: one JSON line of the opened
// report under its lifecycle root.
func (Codec) EncodeLaunch(params clientport.EncodeLaunchParams) ([]byte, error) {
	opened := params.Opened
	lifecycleRoot := params.LifecycleRoot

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
