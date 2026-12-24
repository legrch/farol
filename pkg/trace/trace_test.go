//go:build !(linux && farol_linux_desk)

package trace_test

import (
	"testing"

	"github.com/legrch/farol/pkg/trace"
)

func TestEveryOtherBuildDoesNothing(t *testing.T) {
	trace.Step("any")
	if err := trace.Opened([]string{"-a"}); trace.On || err != nil {
		t.Fatalf("a build without the desk tag has the desk: %v", err)
	}
}
