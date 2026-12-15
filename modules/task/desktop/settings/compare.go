// Package settings is the Task desktop adapter for the current settings
// comparison. It owns no settings writer, Task/provider or admission: the Task
// owner compares the facts the desktop transports and decides nothing else.
package settings

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	contract "github.com/legrch/farol/modules/task/contracts/currentsettings"
	"github.com/legrch/farol/transport/desktop"
)

// Methods exposes the one clock-free comparison. It needs no native runtime and
// activates no Task lifecycle, so it may run concurrently.
func Methods(settings *contract.Contract) map[string]desktop.Method {
	return map[string]desktop.Method{"task.settings.compare": {Concurrent: true, Handle: compare(settings)}}
}

// compare decodes one strict read, asks the Task owner to compare the two
// transported fact documents and echoes both revisions. An owner failure is
// unavailable, never equality.
func compare(settings *contract.Contract) func(context.Context, desktop.Request) (*desktop.Outcome, error) {
	return func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		var body wire.TaskCurrentSettingsCompareRequest
		if !desktop.DecodeRead(request, "TaskCurrentSettingsCompareRequest", &body) {
			return desktop.InvalidRequest()
		}
		result, err := settings.Compare(ctx, contract.Request{Before: []byte(body.Before), Candidate: []byte(body.Candidate)})
		if err != nil || result == nil {
			return &desktop.Outcome{Status: "unavailable", Code: "TASK_CURRENT_SETTINGS_UNAVAILABLE"}, nil
		}
		raw, err := json.Marshal(wire.TaskCurrentSettingsCompareResponse{BeforeRevision: body.BeforeRevision, CandidateRevision: body.CandidateRevision, Changed: result.Changed})
		if err != nil {
			return nil, err
		}
		return &desktop.Outcome{Status: "ok", Data: raw}, nil
	}
}
