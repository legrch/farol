package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// RecoveryProfiles qualifies the selected profile and judges its spelling.
type RecoveryProfiles interface {
	Valid(recovery.RecoveryProfile) bool
	ValidPath(root string) bool
	Qualify(recovery.RecoveryProfile) (QualifiedRecoveryProfile, error)
}

// QualifiedRecoveryProfile retains one qualified profile until Close.
type QualifiedRecoveryProfile interface {
	Roots() (computer, chat recovery.RecoveryRoot, err error)
	TaskRoot() (recovery.RecoveryRoot, error)
	Close() error
}

// RecoveryNamespaces holds the Task directory and inventories the three roots.
type RecoveryNamespaces interface {
	WithTask(ctx context.Context, task recovery.RecoveryRoot, visit func() error) error
	Namespaces(ctx context.Context, computer, chat, task recovery.RecoveryRoot, steps int) error
}
