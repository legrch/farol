//go:build !darwin && !linux

package recovery

import (
	"context"

	"github.com/legrch/farol/pkg/profile"
)

// Namespaces is unsupported on this platform.
func Namespaces(context.Context, profile.Root, profile.Root, profile.Root, int) error {
	return profile.Fail(profile.Unsupported)
}

// WithTask is unsupported on this platform.
func WithTask(context.Context, profile.Root, func() error) error {
	return profile.Fail(profile.Unsupported)
}
