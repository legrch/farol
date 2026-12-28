//go:build darwin || linux

package launch

import (
	"testing"

	execution "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func TestAReleaseIsAnsweredEmptyOrUnknown(t *testing.T) {
	// Without a drain there is nothing to give up.
	if got, data := ask(t, compose(t).methods(t), "computer.launch.release"); got != "ok" || data != "{}" {
		t.Fatal(got, data)
	}
	o := &owners{release: execution.ErrRelease}
	if got, data := ask(t, faked(t, o), "computer.launch.release"); got != "unknown "+execution.ErrRelease.Code() || data != "" {
		t.Fatal(got, data)
	}
}
