package handoff

import (
	"encoding/hex"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// Digest parses one retirement digest: exactly 64 lowercase hexadecimal
// characters that are not all zero. Any other spelling is Invalid.
func Digest(value string) ([32]byte, error) {
	var digest [32]byte
	bytes, err := hex.DecodeString(value)
	if err != nil || len(bytes) != len(digest) || hex.EncodeToString(bytes) != value {
		return digest, domain.ErrHandoffInvalid
	}
	copy(digest[:], bytes)
	if digest == ([32]byte{}) {
		return digest, domain.ErrHandoffInvalid
	}
	return digest, nil
}

// ExitCode parses the exit code of a terminal observation. Empty means no
// known code (nil); otherwise it is the canonical decimal spelling of an
// int32, and any other spelling is Invalid.
func ExitCode(value string) (*int, error) {
	if value == "" {
		return nil, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 32)
	if err != nil || strconv.FormatInt(parsed, 10) != value {
		return nil, domain.ErrHandoffInvalid
	}
	code := int(parsed)
	return &code, nil
}
