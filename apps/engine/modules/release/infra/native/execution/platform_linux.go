//go:build linux && farol_linux_desk

package execution

import (
	"context"
	"time"

	"github.com/legrch/farol/pkg/trace"
)

// A desk build has neither codesign nor LaunchServices: the signatures are not
// checked, and the open the helper asks for is written down for the suite.
func init() {
	defaultVerify = func(context.Context, time.Time, string) error { return nil }
	defaultOpen = func(ctx context.Context, _ time.Time, arguments []string, fence func(context.Context) error) error {
		if err := fence(ctx); err != nil {
			return err
		}
		trace.Step("open-before")
		err := trace.Opened(arguments[1:])
		trace.Step("open-after")
		return err
	}
}
