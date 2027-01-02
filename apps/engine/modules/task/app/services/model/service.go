package model

import (
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

type Service struct {
	file repoport.Config
	busy chan struct{}
}

func New(file repoport.Config) *Service {
	return &Service{
		file: file,
		busy: make(chan struct{}, 1),
	}
}
