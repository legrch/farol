package client

import "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"

// RecoveryProfiles qualifies the selected profile.
type RecoveryProfiles interface {
	Qualify(recovery.RecoveryProfile) (QualifiedRecoveryProfile, error)
}

// QualifiedRecoveryProfile retains one qualified profile until Close.
type QualifiedRecoveryProfile interface {
	Roots() (computer, chat recovery.RecoveryRoot, err error)
	Close() error
}
