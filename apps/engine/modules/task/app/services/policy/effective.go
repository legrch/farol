package policy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// EffectiveQuery is one configured-policy snapshot and the models of the runtime.
type EffectiveQuery struct {
	Config []byte
	Models []codex.RuntimeModel
}

type EffectiveResult struct{ Selection source.Selection }

// Effective is the Codex model that is in force. A saved policy decides as
// ResolveTaskSourceModel does, and one that does not resolve refuses. Only where
// none is saved does the runtime's default model decide.
func (s *Service) Effective(ctx context.Context, query EffectiveQuery) (*EffectiveResult, error) {
	saved, err := Models{Policy: s}.ResolveTaskSourceModel(ctx, query.Config)
	if err != nil {
		return nil, err
	}
	switch {
	case Status(saved.Status) == Ready && saved.Selection != nil:
		return &EffectiveResult{Selection: *saved.Selection}, nil
	case Status(saved.Status) != ConfigMissing:
		return nil, task.ErrAgentModel
	}
	model, err := codex.DefaultModel(query.Models)
	if err != nil {
		return nil, err
	}
	if !runtimeModel(model.Model) || !optional(model.DefaultEffort, effortName) {
		return nil, task.ErrAgentModel
	}
	effort := cloneString(model.DefaultEffort)
	return &EffectiveResult{Selection: source.Selection{
		Harness: "codex", ModelAlias: defaultAlias, Model: model.Model, Effort: effort, ConfigSHA256: defaultDigest(model.Model, effort),
	}}, nil
}

// defaultAlias names the choice that no saved policy made.
const defaultAlias = "default"

// defaultDigest stands for the policy that was not saved: the versioned model and
// effort. Neither may hold a line break.
func defaultDigest(model string, effort *string) string {
	text := "farol-task-default-model/1\n" + model + "\n"
	if effort != nil {
		text += *effort
	}
	sum := sha256.Sum256([]byte(text + "\n"))
	return hex.EncodeToString(sum[:])
}
