package selection

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/publisher"
)

// The table covers what a manifest may say; a document that is no JSON never
// reaches the feed's reader, but it can be a local file.
func TestReadManifestRefusesWhatIsNoJSON(t *testing.T) {
	for _, data := range []string{"", "{", "{}{}"} {
		if _, ok := ReadManifest([]byte(data), publisher.Pin{}); ok {
			t.Fatalf("%q read", data)
		}
	}
}
