//go:build !darwin && !linux

package desktop

import (
	"context"
	"errors"
	"testing"
)

// A listener needs kernel peer credentials, so every portable entry point
// refuses and none hands out an address or a published path.
func TestUnsupportedListenerRefuses(t *testing.T) {
	ctx := context.Background()
	refusal := errors.New("refused by its owner")
	listener, err := Listen(ctx, Endpoint{Unavailable: refusal}, nil, nil, nil)
	if listener != nil || err != refusal {
		t.Fatalf("listen = %v, %v", listener, err)
	}
	var zero Listener
	path, digest, err := zero.PublishLaunch(ctx, []byte("{}"))
	if path != "" || digest != "" || err == nil {
		t.Fatalf("publish = %q, %q, %v", path, digest, err)
	}
	if err := zero.Close(ctx); err == nil {
		t.Fatal("close succeeded")
	}
	if path, token := zero.Address(); path != "" || token != "" {
		t.Fatalf("address = %q, %q", path, token)
	}
}
