package recovery

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/preservation"
)

func TestDiscoverCommandIsNamed(t *testing.T) {
	d := Dependencies{BuildID: build, Now: time.Now}
	if NewDiscover(d).Name != "discover-preserved-profile" {
		t.Fatal("name changed")
	}
	if NewDiscover(d).Run(flags(installedRoot), nil, nil, io.Discard) != 2 {
		t.Fatal("the installed namespace was accepted")
	}
}

// Discovery and observation are separate entries over their own services.
func TestDiscoverRunsOnlyTheDiscovery(t *testing.T) {
	discovered := 0
	d := Dependencies{BuildID: build, Now: time.Now, Observe: func(context.Context, preservation.ObserveQuery) (*preservation.ObserveResult, error) {
		t.Fatal("discovery observed")
		return nil, nil
	}, Discover: func(context.Context, preservation.DiscoverQuery) (*preservation.DiscoverResult, error) {
		discovered++
		return &preservation.DiscoverResult{}, nil
	}}
	var read, write time.Time
	var diagnostics bytes.Buffer
	out := &stream{Buffer: &bytes.Buffer{}, read: &read, write: &write}
	// The service never visits, so no line is confirmed.
	if code := RunDiscover(d, flags(devRoot), &stream{Buffer: bytes.NewBufferString("{}\n"), read: &read, write: &write}, out, &diagnostics); code != 1 || discovered != 1 || out.Len() != 0 || diagnostics.String() != observeUnconfirmed {
		t.Fatalf("discover = %d, %d calls, %q", code, discovered, diagnostics.String())
	}
}
