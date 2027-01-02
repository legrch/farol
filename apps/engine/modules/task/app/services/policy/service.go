// Package policy resolves configured Task model choices without executing
// a harness or inferring catalogue, account or permission facts.
package policy

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

type Deps struct {
	Policy    capabilityport.TaskPolicy
	Catalogue clientport.TaskModelCatalogueDecoder
}

type Service struct {
	policy    capabilityport.TaskPolicy
	catalogue clientport.TaskModelCatalogueDecoder
}

func New(d Deps) *Service {
	return &Service{
		policy:    d.Policy,
		catalogue: d.Catalogue,
	}
}

const maxCatalogueBytes = 1 << 20
const catalogueInvalid = "TASK_MODEL_CATALOGUE_INVALID"
const CatalogueUnavailable = "TASK_MODEL_CATALOGUE_UNAVAILABLE"
const catalogueConfigUnavailable = "TASK_MODEL_CONFIG_UNAVAILABLE"

type CatalogueFailure struct {
	Code string
}

func (f *CatalogueFailure) Error() string { return f.Code }
