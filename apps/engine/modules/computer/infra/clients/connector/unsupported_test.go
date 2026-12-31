//go:build !darwin && !linux

package connector

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestLoadIsRefusedElsewhere(t *testing.T) {
	if _, err := (Entry{}).Load("x"); failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
}
