package model

import (
	"context"
	"encoding/json"

	contract "github.com/legrch/farol/apps/engine/modules/task/contracts/policy"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// resolve is the pure policy read. The compiled harness list describes
// implementations, never permissions or runtime model availability, and no
// Task or native provider owner is opened. It needs no native runtime and
// activates no Task lifecycle, so it may run concurrently.
func resolve(policy *contract.Contract) envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		var body wire.TaskModelPolicyRequest
		if !envelope.DecodeRead(request, "TaskModelPolicyRequest", &body) {
			return envelope.InvalidRequest()
		}
		result, err := policy.Resolve(ctx, contract.Request{Config: body.Config, Selection: body.Selection})
		if err != nil {
			return &envelope.Outcome{Status: "unavailable", Code: "TASK_MODEL_POLICY_UNAVAILABLE"}, nil
		}
		out := wire.TaskModelPolicyResponse{Revision: body.Revision, Status: result.Status}
		if result.Selection != nil {
			out.Selection = &wire.TaskModelPolicySelection{Harness: result.Selection.Harness, ModelAlias: result.Selection.ModelAlias, Model: result.Selection.Model, Effort: result.Selection.Effort}
			digest := result.ConfigSHA256
			out.ConfigSha256 = &digest
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return nil, err
		}
		return &envelope.Outcome{Status: "ok", Data: raw}, nil
	}}
}

// Ready answers in process whether the saved policy resolves a model for a
// selection.
func Ready(policy *contract.Contract) func(context.Context, []byte, []byte) (bool, error) {
	return func(ctx context.Context, config, selection []byte) (bool, error) {
		result, err := policy.Resolve(ctx, contract.Request{Config: config, Selection: selection})
		if err != nil {
			return false, err
		}
		return result.Status == "ready", nil
	}
}
