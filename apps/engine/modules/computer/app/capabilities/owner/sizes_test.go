package owner

import (
	"testing"
)

func TestSizes(t *testing.T) {
	o := composed(t)
	if o.Sizes() != o.Writes.Digester {
		t.Fatal("another digester")
	}
	o.Writes.Digester = nil
	if o.Sizes() != nil {
		t.Fatal("detached digester kept")
	}
}
