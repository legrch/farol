// Package policy publishes Task's pure model-policy decision. It grants no
// account, provider, process, workspace or Task lifecycle authority.
package policy

import (
	"bytes"
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
)

type Request struct {
	Config, Selection []byte
}

type Selection struct {
	Harness, ModelAlias, Model string
	Effort                     *string
}

type Response struct {
	Status       string
	Selection    *Selection
	ConfigSHA256 string
}

type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

// resolver is what this contract asks of the model policy service.
type resolver interface {
	Resolve(context.Context, policy.ResolveQuery) (*policy.ResolveResult, error)
}

type Contract struct{ service resolver }

func New(service resolver) *Contract {
	// A nil service must stay absent so that Resolve refuses it.
	if service == (*policy.Service)(nil) {
		return &Contract{}
	}
	return &Contract{service: service}
}

// detached copies what the service may read. It refuses a longer value by its
// length alone, so that one is not copied.
func detached(raw []byte, limit int) []byte {
	if len(raw) > limit {
		return raw
	}
	return bytes.Clone(raw)
}

func (c *Contract) Resolve(ctx context.Context, in Request) (*Response, error) {
	if c == nil || c.service == nil || ctx == nil || ctx.Err() != nil {
		return nil, &Failure{Code: "TASK_MODEL_POLICY_UNAVAILABLE"}
	}
	result, err := c.service.Resolve(ctx, policy.ResolveQuery{Config: detached(in.Config, policy.MaxPolicyBytes), Selection: detached(in.Selection, policy.MaxSelectionBytes)})
	if ctx.Err() != nil || err != nil {
		return nil, &Failure{Code: "TASK_MODEL_POLICY_UNAVAILABLE"}
	}
	out := &Response{Status: string(result.Status)}
	switch result.Status {
	case policy.Ready:
		if result.Selection == nil || len(result.ConfigSHA256) != 64 {
			return nil, &Failure{Code: "TASK_MODEL_POLICY_UNAVAILABLE"}
		}
		selected := result.Selection
		out.Selection = &Selection{Harness: selected.Harness, ModelAlias: selected.ModelAlias, Model: selected.Model}
		if selected.Effort != nil {
			effort := *selected.Effort
			out.Selection.Effort = &effort
		}
		out.ConfigSHA256 = result.ConfigSHA256
	case policy.ConfigMissing, policy.ConfigInvalid, policy.SelectionInvalid, policy.HarnessMissing, policy.HarnessUnsupported, policy.ModelMissing, policy.Unavailable:
	default:
		return nil, &Failure{Code: "TASK_MODEL_POLICY_UNAVAILABLE"}
	}
	return out, nil
}
