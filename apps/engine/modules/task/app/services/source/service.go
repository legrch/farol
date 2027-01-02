// Package source derives saved Task source metadata without authority,
// IO, ambient clocks, catalogue selection or execution. Full ProductSettings
// parsing remains at the transport boundary; reduced facts cannot certify
// omitted Settings fields.
package source

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

const (
	MaxSnapshotBytes = 1 << 20
	Invalid          = "TASK_CURRENT_SOURCE_INVALID"
	Unavailable      = "TASK_CURRENT_SOURCE_UNAVAILABLE"
	Available        = "available"
	Absent           = "absent"
)

type Service struct {
	decoder  clientport.TaskCurrentSettingsDecoder
	resolver capabilityport.TaskSourceModelResolver
}

func New(decoder clientport.TaskCurrentSettingsDecoder, resolver capabilityport.TaskSourceModelResolver) *Service {
	return &Service{
		decoder:  decoder,
		resolver: resolver,
	}
}
