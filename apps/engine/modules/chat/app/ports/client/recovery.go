package client

import "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"

// RecoveryProfiles qualifies the selected profile.
type RecoveryProfiles interface {
	Qualify(recovery.RecoveryProfile) (QualifiedRecoveryProfile, error)
}

// QualifiedRecoveryProfile retains one qualified profile until Close.
type QualifiedRecoveryProfile interface {
	Roots() (*RootsResult, error)
	Close() error
}

type RootsResult struct {
	Computer recovery.RecoveryRoot
	Chat     recovery.RecoveryRoot
}
