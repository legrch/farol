//go:build !darwin && !linux

package daemon

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

func TestConnectionsAreUnavailableOffDarwinAndLinux(t *testing.T) {
	if _, err := NewConnections("").Attach(context.Background(), clientport.CodexHost{}); err == nil {
		t.Fatal("attached")
	}
}
