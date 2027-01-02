package owner

import (
	"testing"
)

func TestSettingsEngine(t *testing.T) {
	o := composed(t)
	if o.SettingsEngine() == nil || o.SettingsEngine() == o.SettingsEngine() {
		t.Fatal("each attempt needs a fresh engine")
	}
}
