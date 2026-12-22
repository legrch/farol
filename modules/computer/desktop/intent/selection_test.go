package intent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/transport/desktop"
)

func TestResolutionMapsTheRequestDigestAndCapture(t *testing.T) {
	f := newFixture()
	in := resolution()
	got, err := f.adapter.Resolve(context.Background(), "resolve", in)
	if err != nil || *got != resolved(response, capture) || desktop.ValidateValue("ChatReadIntentResolved", got) != nil {
		t.Fatal(got, err)
	}
	raw, _ := json.Marshal(in)
	c := f.owner.resolve
	if c.OperationID != "resolve" || c.Invalid || c.Receipt != held || c.Digest != sha256.Sum256(raw) || c.Request.Effort != in.Requested.Effort || c.Request.Model != nil {
		t.Fatalf("%+v", c)
	}
	if _, err = c.Catalogue(); err != nil || f.catalogued.DefaultHarness != "browser" {
		t.Fatal(err)
	}
	unbounded := capture
	unbounded.Resolution.ConfigSHA256 = strings.Repeat("x", 1<<12)
	if !c.Valid(capture) || c.Valid(unbounded) {
		t.Fatal("output validator")
	}
	in.Profiles = nil
	_, _ = f.adapter.Resolve(context.Background(), "resolve", in)
	if !f.owner.resolve.Invalid {
		t.Fatal("invalid request accepted")
	}
}

func TestSelectionMappingKeepsEveryField(t *testing.T) {
	if portSelection(wireSelection(selected)) != selected {
		t.Fatal("selection changed", wireSelection(selected))
	}
}
