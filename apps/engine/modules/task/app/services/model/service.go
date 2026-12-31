package model

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

type Service struct {
	file repo.Config
	busy chan struct{}
}

func New(file repo.Config) *Service {
	return &Service{file: file, busy: make(chan struct{}, 1)}
}
