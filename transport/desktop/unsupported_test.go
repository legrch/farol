//go:build !darwin && !linux

package desktop

import (
	"context"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The connector needs kernel peer credentials, so every portable entry point
// refuses and none hands out an endpoint or a published path.
func TestUnsupportedConnectorRefuses(t *testing.T) {
	ctx := context.Background()
	listener, err := StartConnector(ctx, wire.ComputerConnectorBinding{}, nil, nil)
	if listener != nil || !errors.Is(err, ErrConnectorUnavailable) {
		t.Fatalf("start = %v, %v", listener, err)
	}
	var zero ConnectorListener
	path, digest, err := zero.PublishLaunch(ctx, []byte("{}"))
	if path != "" || digest != "" || !errors.Is(err, ErrConnectorUnavailable) {
		t.Fatalf("publish = %q, %q, %v", path, digest, err)
	}
	if err := zero.Close(ctx); !errors.Is(err, ErrConnectorUnavailable) {
		t.Fatalf("close = %v", err)
	}
	if endpoint := zero.Endpoint(); endpoint != (wire.ComputerConnectorEndpoint{}) {
		t.Fatalf("endpoint = %+v", endpoint)
	}
}
