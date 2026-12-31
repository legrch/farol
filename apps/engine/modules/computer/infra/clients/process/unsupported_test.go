//go:build !darwin

package process

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func refusedNatively(t *testing.T, name string, err error) {
	t.Helper()
	var failure *processdomain.NativeFailure
	if !errors.As(err, &failure) {
		t.Error(name, "was not refused as a native failure", err)
	}
}

func TestUnsupportedPlatformRefusesToStart(t *testing.T) {
	refusedNatively(t, "configure", configure(&exec.Cmd{}))
	checked := false
	child, err := nativeBoundary{}.Start(context.Background(), Command{}, func(context.Context) error { checked = true; return nil }, io.Discard, io.Discard)
	refusedNatively(t, "Start", err)
	if child != nil || checked {
		t.Error("Start returned a child or ran its check", child, checked)
	}
	watched, channel, err := nativeWatchdogHost{}.Start(context.Background(), ExecutablePin{}, "", func() error { checked = true; return nil })
	refusedNatively(t, "watchdog Start", err)
	if watched != nil || channel != nil || checked {
		t.Error("watchdog Start returned a process or ran its check", watched, channel, checked)
	}
	if got := exitDetails(&os.ProcessState{}); got != (exit{}) {
		t.Error("exit details were invented", got)
	}
}

func TestUnsupportedPlatformRefusesToMeasure(t *testing.T) {
	ctx := context.Background()
	release, err := measureLaunch(ctx, Command{}, &confinedLaunch{})
	refusedNatively(t, "measureLaunch", err)
	if release != nil {
		t.Error("measureLaunch returned a release")
	}
	retained, err := retainLaunch(ctx, Command{}, &confinedLaunch{})
	refusedNatively(t, "retainLaunch", err)
	if retained != nil {
		t.Error("retainLaunch returned a measurement")
	}
	refusedNatively(t, "recheckPythonAlias", recheckPythonAlias(ctx, &pythonAliasMeasurement{}))
}

func TestUnsupportedPlatformHasNoFacts(t *testing.T) {
	ctx := context.Background()
	facts := nativePlatformFacts{}
	if uid := facts.effectiveUID(); uid != 0 {
		t.Error("effective UID was observed", uid)
	}
	platform, err := facts.platform(ctx)
	refusedNatively(t, "platform", err)
	if platform != (platformFacts{}) {
		t.Error("platform was observed", platform)
	}
	backend, err := facts.backend(ctx)
	refusedNatively(t, "backend", err)
	if backend != "" {
		t.Error("backend was observed", backend)
	}
	file, err := facts.file(ctx, "/bin/sh")
	refusedNatively(t, "file", err)
	if file != (platformFileFacts{}) {
		t.Error("file was observed", file)
	}
	directory, err := facts.directory(ctx, "/")
	refusedNatively(t, "directory", err)
	if directory != (platformDirectoryFacts{}) {
		t.Error("directory was observed", directory)
	}
}

func TestUnsupportedPlatformHasNoHostRuntime(t *testing.T) {
	ctx := context.Background()
	plan, err := DiscoverInstalledHostRuntime(ctx)
	if plan != nil || !errors.Is(err, errHostRuntime) {
		t.Error("discovered a host runtime", plan, err)
	}
	if err := (nativePlatformFacts{}).hostRuntime(ctx, &HostRuntimePlan{}); !errors.Is(err, errHostRuntime) {
		t.Error("qualified a host runtime", err)
	}
}
