// Package model retires the managed Codex settings of older builds.
package model

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/config"
)

type Service struct {
	file repo.Config
	busy chan struct{}
}

func New(file repo.Config) *Service { return &Service{file: file, busy: make(chan struct{}, 1)} }

type RollbackCommand struct{}
type RollbackResult struct {
	Status, Code     string
	Block, Selection bool
}

const Failed = "MODEL_CONFIG_ROLLBACK_FAILED"
const Unknown = "MODEL_CONFIG_ROLLBACK_UNKNOWN"

func (s *Service) Rollback(ctx context.Context, _ RollbackCommand) (*RollbackResult, error) {
	select {
	case s.busy <- struct{}{}:
		defer func() { <-s.busy }()
	default:
		return refusal(Failed), nil
	}
	if ctx.Err() != nil {
		return refusal(Failed), nil
	}
	current, err := s.file.Read()
	defer s.file.Close()
	if errors.Is(err, config.ErrLink) {
		return refusal(config.ErrLink.Error()), nil
	}
	if err != nil {
		return refusal(Failed), nil
	}
	edit, err := config.Rollback(current.Text)
	if err != nil {
		return refusal(config.ErrMalformed.Error()), nil
	}
	if ctx.Err() != nil {
		return refusal(Failed), nil
	}
	if edit.Selection || edit.Block {
		if err = s.file.Save(current, edit.Text); err != nil {
			if errors.Is(err, config.ErrLink) {
				return refusal(config.ErrLink.Error()), nil
			}
			if errors.Is(err, config.ErrChanged) {
				return refusal(Failed), nil
			}
			return uncertain(), nil
		}
	}
	// A failed sweep must never keep another copy from being cleaned.
	swept := s.file.Sweep()
	cleaned := s.file.Backups(config.Clean)
	if swept != nil || cleaned != nil {
		return uncertain(), nil
	}
	return &RollbackResult{Status: "done", Block: edit.Block, Selection: edit.Selection}, nil
}

func refusal(code string) *RollbackResult { return &RollbackResult{Status: "refused", Code: code} }
func uncertain() *RollbackResult          { return &RollbackResult{Status: "unknown", Code: Unknown} }
