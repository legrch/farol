package modelpolicy

import (
	"context"
	"strings"

	kerneldigest "github.com/legrch/farol/pkg/kernel/domain/digest"
)

// IdentityQuery is one configured-policy snapshot.
type IdentityQuery struct{ Config []byte }

// IdentityResult describes the complete configured policy, including harnesses
// unsupported by this build. A valid identity grants no execution authority.
type IdentityResult struct {
	Status       Status
	ConfigSHA256 string
}

// Identity uses the same semantic validation and canonical bytes as Resolve,
// without selecting a harness or consulting the supported harness list.
func (s *Service) Identity(_ context.Context, query IdentityQuery) (*IdentityResult, error) {
	configJSON := query.Config
	if s == nil || s.decoder == nil {
		return &IdentityResult{Status: Unavailable}, nil
	}
	if len(configJSON) > MaxPolicyBytes {
		return &IdentityResult{Status: ConfigInvalid}, nil
	}
	p, err := s.decoder.DecodePolicy(append([]byte(nil), configJSON...))
	if err != nil {
		return &IdentityResult{Status: ConfigInvalid}, nil
	}
	if p == nil {
		return &IdentityResult{Status: ConfigMissing}, nil
	}
	if !validPolicy(*p) {
		return &IdentityResult{Status: ConfigInvalid}, nil
	}
	if s.digester == nil {
		return &IdentityResult{Status: Unavailable}, nil
	}
	canonical, err := canonicalPolicy(*p)
	if err != nil {
		return &IdentityResult{Status: Unavailable}, nil
	}
	digest, err := s.digester.Digest(canonical)
	if err != nil || !kerneldigest.Valid(digest) {
		return &IdentityResult{Status: Unavailable}, nil
	}
	return &IdentityResult{Status: Ready, ConfigSHA256: strings.Clone(digest)}, nil
}
