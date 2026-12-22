package port

import (
	release "github.com/legrch/farol/modules/release/domain"
)

// HelperRelaunchHint is correlation data, not authority to launch or acquire a
// busy owner lease. The native codec fixes the existing JSON representation.
type HelperRelaunchHint struct {
	OperationID, Action, Phase, BuildID string
	Helper                              release.HelperSelfIdentity
}

// HelperRelaunchCodec returns captured compact ASCII-safe JSON without a line
// terminator, bounded to 2048 encoded bytes. It retains no mutable input/output
// aliases and returns closed helper_protocol_size/encoding failures. Trusted
// composition supplies a non-panicking implementation without a typed nil.
type HelperRelaunchCodec interface {
	Relaunch(HelperRelaunchHint) ([]byte, error)
}
