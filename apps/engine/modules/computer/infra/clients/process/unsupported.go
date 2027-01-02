//go:build !darwin

package process

import (
	"context"
	"io"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

type nativeBoundary struct {
	qualification Qualification
}

func (nativeBoundary) Start(context.Context, Command, func(context.Context) error, io.Writer, io.Writer) (owned, error) {
	return nil, &domain.NativeFailure{}
}

func DiscoverInstalledHostRuntime(context.Context) (*HostRuntimePlan, error) {
	return nil, errHostRuntime
}

func (nativePlatformFacts) hostRuntime(context.Context, *HostRuntimePlan) error {
	return errHostRuntime
}

func retainLaunch(context.Context, Command, *confinedLaunch) (*retainedLaunchMeasurement, error) {
	return nil, &domain.NativeFailure{}
}

// No fallback, observed-platform approval or emulation route.
type nativePlatformFacts struct{}

func (nativePlatformFacts) effectiveUID() uint32 { return 0 }
func (nativePlatformFacts) platform(context.Context) (platformFacts, error) {
	return platformFacts{}, &domain.NativeFailure{}
}
func (nativePlatformFacts) backend(context.Context) (string, error) {
	return "", &domain.NativeFailure{}
}
func (nativePlatformFacts) file(context.Context, string) (platformFileFacts, error) {
	return platformFileFacts{}, &domain.NativeFailure{}
}
func (nativePlatformFacts) directory(context.Context, string) (platformDirectoryFacts, error) {
	return platformDirectoryFacts{}, &domain.NativeFailure{}
}

func recheckPythonAlias(context.Context, *pythonAliasMeasurement) error {
	return &domain.NativeFailure{}
}

type nativeWatchdogHost struct{}

func (nativeWatchdogHost) Start(context.Context, ExecutablePin, string, func() error) (watchdogProcess, watchdogChannel, error) {
	return nil, nil, &domain.NativeFailure{}
}
