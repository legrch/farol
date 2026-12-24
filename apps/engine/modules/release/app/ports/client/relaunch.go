package client

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// HelperRelaunchEffects belongs to the SAME admitted native operation owner.
// SelfIdentity measures this process, never input. LaunchTarget consumes one
// actual dispatch and joins the exact child Wait and all output producers. A
// substituted slot, late result or unknown cleanup remains refused.
// Native composition retains the original deadline, routes and lease throughout.
// These ports declare required effects; they do not supply a launch capability.
type HelperRelaunchEffects interface {
	SelfIdentity(context.Context) (release.HelperSelfIdentity, error)
	LaunchTarget(context.Context, release.HelperSelfIdentity) error
}

// HelperRollbackRelaunchEffects launches the verified source restored into the
// absolute installation slot. It belongs to the same admitted native owner.
type HelperRollbackRelaunchEffects interface {
	LaunchPrevious(context.Context) error
}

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
