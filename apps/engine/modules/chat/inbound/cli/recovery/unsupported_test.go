//go:build !darwin && !linux

package recovery

import (
	"io"
	"testing"
	"time"
)

func TestInspectPreparedExitsTwoWithoutIO(t *testing.T) {
	command := NewInspectPrepared(Dependencies{BuildID: build, Now: time.Now})
	if command.Name != "inspect-prepared-empty-recovery" || command.Run(flags(devRoot), nil, nil, io.Discard) != 2 {
		t.Fatal("prepared inspection ran on an unqualified platform")
	}
}
