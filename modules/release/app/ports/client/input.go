package client

import (
	release "github.com/legrch/farol/modules/release/domain"
)

// HelperInputDecoder is a trusted, bounded structural decoder. Implementations
// reject ambiguous JSON, unknown/missing keys, nulls and incorrect field types.
// The composition root supplies a nonnil implementation that does not panic.
type HelperInputDecoder interface {
	Decode([]byte) (release.HelperRequest, error)
}
