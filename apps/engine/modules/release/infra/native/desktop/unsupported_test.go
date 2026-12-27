//go:build !darwin

package desktop

import (
	"bytes"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"os"
	"testing"
)

func TestRunRefusesUnsupportedPlatform(t *testing.T) {
	var diagnostics bytes.Buffer
	if code := Run("", nil, nil, nil, &diagnostics, nil); code != 78 || diagnostics.String() != "desktop_launcher_unsupported\n" {
		t.Fatalf("code %d diagnostics %q", code, diagnostics.String())
	}
}

func TestChannelIsNeverAvailable(t *testing.T) {
	receive, send, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*Channel{NewChannel(nil, nil), NewChannel(send, receive)} {
		if c.Available() || c.Retain(t.Context(), release.HelperRequest{}, release.HelperSelfIdentity{}) == nil {
			t.Fatal("a channel without a launcher")
		}
	}
	if send.Close() == nil || receive.Close() == nil {
		t.Fatal("the descriptors stayed open")
	}
}
