// Package model retires the managed Codex settings of older builds.
package model

import (
	"context"
	"errors"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/config"
)

type RollbackModelResult struct {
	Status    string
	Code      string
	Block     bool
	Selection bool
}

func (s *Service) RollbackModel(ctx context.Context) (*RollbackModelResult, error) {
	select {
	case s.busy <- struct{}{}:
		defer func() { <-s.busy }()
	default:
		return refusal(rollbackFailed), nil
	}
	if ctx.Err() != nil {
		return refusal(rollbackFailed), nil
	}
	current, err := s.file.ReadConfig()
	defer s.file.Close()
	if errors.Is(err, domain.ErrConfigLink) {
		return refusal(domain.ErrConfigLink.Error()), nil
	}
	if err != nil {
		return refusal(rollbackFailed), nil
	}
	edit, err := config.Rollback(current.Text)
	if err != nil {
		return refusal(domain.ErrConfigMalformed.Error()), nil
	}
	if ctx.Err() != nil {
		return refusal(rollbackFailed), nil
	}
	if edit.Selection || edit.Block {
		if err = s.file.SaveConfig(repoport.SaveConfigParams{
			Before: current,
			Text:   edit.Text,
		}); err != nil {
			if errors.Is(err, domain.ErrConfigLink) {
				return refusal(domain.ErrConfigLink.Error()), nil
			}
			if errors.Is(err, domain.ErrConfigChanged) {
				return refusal(rollbackFailed), nil
			}
			return uncertain(), nil
		}
	}
	// A failed sweep must never keep another copy from being cleaned.
	swept := s.file.SweepConfig()
	cleaned := s.file.CleanBackups(config.Clean)
	if swept != nil || cleaned != nil {
		return uncertain(), nil
	}
	return &RollbackModelResult{
		Status:    "done",
		Block:     edit.Block,
		Selection: edit.Selection,
	}, nil
}

const rollbackFailed = "MODEL_CONFIG_ROLLBACK_FAILED"
const rollbackUnknown = "MODEL_CONFIG_ROLLBACK_UNKNOWN"

func refusal(code string) *RollbackModelResult {
	return &RollbackModelResult{
		Status: "refused",
		Code:   code,
	}
}

func uncertain() *RollbackModelResult {
	return &RollbackModelResult{
		Status: "unknown",
		Code:   rollbackUnknown,
	}
}
