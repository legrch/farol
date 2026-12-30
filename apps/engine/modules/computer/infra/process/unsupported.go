//go:build !darwin

package process

import (
	"context"
	"io"
	"os"
	"os/exec"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func configure(*exec.Cmd) error         { return &processdomain.NativeFailure{} }
func exitDetails(*os.ProcessState) exit { return exit{} }

type nativeBoundary struct{ qualification Qualification }

func (nativeBoundary) Start(context.Context, Command, func(context.Context) error, io.Writer, io.Writer) (owned, error) {
	return nil, &processdomain.NativeFailure{}
}

func DiscoverInstalledHostRuntime(context.Context) (*HostRuntimePlan, error) {
	return nil, errHostRuntime
}

func (nativePlatformFacts) hostRuntime(context.Context, *HostRuntimePlan) error {
	return errHostRuntime
}

func measureLaunch(context.Context, Command, *confinedLaunch) (func(), error) {
	return nil, &processdomain.NativeFailure{}
}

func retainLaunch(context.Context, Command, *confinedLaunch) (*retainedLaunchMeasurement, error) {
	return nil, &processdomain.NativeFailure{}
}

// No fallback, observed-platform approval or emulation route.
type nativePlatformFacts struct{}

func (nativePlatformFacts) effectiveUID() uint32 { return 0 }
func (nativePlatformFacts) platform(context.Context) (platformFacts, error) {
	return platformFacts{}, &processdomain.NativeFailure{}
}
func (nativePlatformFacts) backend(context.Context) (string, error) {
	return "", &processdomain.NativeFailure{}
}
func (nativePlatformFacts) file(context.Context, string) (platformFileFacts, error) {
	return platformFileFacts{}, &processdomain.NativeFailure{}
}
func (nativePlatformFacts) directory(context.Context, string) (platformDirectoryFacts, error) {
	return platformDirectoryFacts{}, &processdomain.NativeFailure{}
}

func recheckPythonAlias(context.Context, *pythonAliasMeasurement) error {
	return &processdomain.NativeFailure{}
}

type nativeWatchdogHost struct{}

func (nativeWatchdogHost) Start(context.Context, ExecutablePin, string, func() error) (watchdogProcess, watchdogChannel, error) {
	return nil, nil, &processdomain.NativeFailure{}
}
