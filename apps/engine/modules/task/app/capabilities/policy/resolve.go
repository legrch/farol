package policy

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

// Resolve checks the policy before the request, and digests only a complete choice.
func (c *Capability) Resolve(ctx context.Context, input capabilityport.ResolveParams) (policy.Resolution, error) {
	config, selection := input.Config, input.Selection

	p, status := c.snapshot(ctx, config)
	if status != policy.Ready {
		return policy.Resolution{Status: status}, nil
	}
	if len(selection) > policy.MaxSelectionBytes {
		return policy.Resolution{Status: policy.SelectionInvalid}, nil
	}
	request, err := c.decoder.DecodeSelection(append([]byte(nil), selection...))
	if err != nil {
		return policy.Resolution{Status: policy.SelectionInvalid}, nil
	}
	result := p.Select(request, c.supported)
	if result.Status == policy.Ready {
		hash, ok := c.identity(*p)
		if !ok {
			return policy.Resolution{Status: policy.Unavailable}, nil
		}
		result.ConfigSHA256 = hash
	}
	return result, nil
}
