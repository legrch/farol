package policy

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

var errInvalid = errors.New("invalid model policy")

func (c *Capability) FindPolicy(_ context.Context, config []byte) (*policy.Policy, error) {
	if c == nil || c.decoder == nil {
		return nil, domain.ErrUnavailable
	}
	if len(config) > policy.MaxPolicyBytes {
		return nil, errInvalid
	}
	p, err := c.decoder.FindPolicy(append([]byte(nil), config...))
	if err != nil || p != nil && !p.Valid() {
		return nil, errInvalid
	}
	return p, nil
}
