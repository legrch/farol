// Package model is the Task desktop adapter for the model reads. Each action
// lives in its own file; this file only names the methods.
package model

import (
	contract "github.com/legrch/farol/modules/task/contracts/modelpolicy"
	"github.com/legrch/farol/transport/desktop"
)

// Methods exposes the pure model reads. They need no native runtime and
// activate no Task lifecycle.
func Methods(catalogue *contract.CatalogueContract) map[string]desktop.Method {
	return map[string]desktop.Method{"task.models.describe": describe(catalogue)}
}
