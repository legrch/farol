//go:build !darwin && !linux

package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestUnsupportedTouchesNothing(t *testing.T) {
	var disk Disk
	_, found, read := disk.Read("x", Class{})
	for _, err := range []error{read, disk.Directory("x"), disk.Replace("x", Class{}, nil, nil), disk.Create("x", Class{}, nil, nil)} {
		if failure.Of(err) != failure.Unavailable {
			t.Errorf("%v", err)
		}
	}
	if found {
		t.Error("found a record")
	}
}
