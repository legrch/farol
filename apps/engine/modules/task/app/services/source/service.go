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
