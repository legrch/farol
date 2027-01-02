//go:build unix

package process

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestSpawnClassifiesAStartThatRanNothing(t *testing.T) {
	_, err := Spawn([]string{"/nonexistent/anchor"}, Command{
		Path:      "/bin/true",
		Directory: "/",
	})
	if !errors.Is(err, ErrNotStarted) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
}
