package document

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// What is served is read under the gate of the served publication.
func TestServedIsNoneBeforeAPublication(t *testing.T) {
	d := newDocumented(t)
	if d.Served() != (settings.Served{Kind: settings.ServedNone}) {
		t.Fatal("something is served before a publication")
	}
	if done, err := d.publish(t, kept(t, bound), nil); !done || err != nil || d.Served().Kind != settings.ServedGranted || d.Served().Publication == nil {
		t.Fatal(done, err, d.Served().Kind)
	}
}
