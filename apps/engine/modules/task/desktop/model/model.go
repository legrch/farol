// Package model is the Task desktop adapter for the model reads: the policy
// resolution and the catalogue description. Each action lives in its own file;
// this file only names the methods.
package model

import (
	contract "github.com/legrch/farol/apps/engine/modules/task/contracts/policy"
	"github.com/legrch/farol/transport/desktop"
)

// Methods exposes the pure model reads. They need no native runtime and
// activate no Task lifecycle.
func Methods(policy *contract.Contract, catalogue *contract.CatalogueContract) map[string]desktop.Method {
	return map[string]desktop.Method{"task.model.resolve": resolve(policy), "task.models.describe": describe(catalogue)}
}
