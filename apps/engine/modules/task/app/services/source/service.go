// Package source derives saved Task source metadata without authority,
// IO, ambient clocks, catalogue selection or execution. Full ProductSettings
// parsing remains at the transport boundary; reduced facts cannot certify
// omitted Settings fields.
package source

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

type Service struct {
	decoder  client.TaskCurrentSettingsDecoder
	resolver capability.TaskSourceModelResolver
}

func New(decoder client.TaskCurrentSettingsDecoder, resolver capability.TaskSourceModelResolver) *Service {
	return &Service{decoder: decoder, resolver: resolver}
}
