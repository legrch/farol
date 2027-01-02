package claude

import (
	"encoding/json"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/pkg/ipc"
)

const maximum = 4096

func encode(value claude.Launch) ([]byte, error) {
	if !value.Valid() {
		return nil, domain.ErrLifecycleMarker
	}
	data, err := ipc.Stringify(struct {
		Schema     int    `json:"schema"`
		File       string `json:"launchFile"`
		SHA256     string `json:"launchSha256"`
		RuntimeID  string `json:"runtimeId"`
		Generation string `json:"connectorGeneration"`
	}{1, value.File, value.SHA256, value.RuntimeID, strconv.FormatUint(value.Generation, 10)})
	if err != nil || len(data) > maximum {
		return nil, domain.ErrLifecycleMarker
	}
	return data, nil
}

func decode(data []byte) (*claude.Launch, error) {
	var fields map[string]json.RawMessage
	if len(data) > maximum || ipc.ValidateJSON(data) != nil || json.Unmarshal(data, &fields) != nil || len(fields) != 5 || string(fields["schema"]) != "1" {
		return nil, domain.ErrLifecycleMarker
	}
	var value claude.Launch
	var generation string
	if json.Unmarshal(fields["launchFile"], &value.File) != nil ||
		json.Unmarshal(fields["launchSha256"], &value.SHA256) != nil ||
		json.Unmarshal(fields["runtimeId"], &value.RuntimeID) != nil ||
		json.Unmarshal(fields["connectorGeneration"], &generation) != nil {
		return nil, domain.ErrLifecycleMarker
	}
	number, err := strconv.ParseUint(generation, 10, 64)
	value.Generation = number
	if err != nil || strconv.FormatUint(number, 10) != generation || !value.Valid() {
		return nil, domain.ErrLifecycleMarker
	}
	return &value, nil
}
