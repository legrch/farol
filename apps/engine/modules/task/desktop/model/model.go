// Package model answers in process what the settings writer asks of Task's model
// policy.
package model

import (
	"context"

	contract "github.com/legrch/farol/apps/engine/modules/task/contracts/policy"
)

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
