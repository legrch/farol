// Package policy interprets the saved model policy for Task.
package policy

import (
	"context"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

type Deps struct {
	Decoder   clientport.TaskModelPolicyDecoder
	Digester  clientport.TaskModelPolicyDigester
	Supported []string
}

type Capability struct {
	decoder   clientport.TaskModelPolicyDecoder
	digester  clientport.TaskModelPolicyDigester
	supported []string
}

func New(d Deps) *Capability {
	return &Capability{
		decoder:   d.Decoder,
		digester:  d.Digester,
		supported: slices.Clone(d.Supported),
	}
}

func (c *Capability) snapshot(ctx context.Context, config []byte) (*policy.Policy, policy.Status) {
	p, err := c.FindPolicy(ctx, config)
	switch {
	case err == errInvalid:
		return nil, policy.ConfigInvalid
	case err != nil:
		return nil, policy.Unavailable
	case p == nil:
		return nil, policy.ConfigMissing
	default:
		return p, policy.Ready
	}
}

func (c *Capability) identity(p policy.Policy) (string, bool) {
	if c.digester == nil {
		return "", false
	}
	hash, err := c.digester.Digest(p)
	if err != nil || !digest.Valid(hash) {
		return "", false
	}
	return strings.Clone(hash), true
}
