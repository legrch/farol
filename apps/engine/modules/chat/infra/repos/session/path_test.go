package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
	"github.com/legrch/farol/tests/support/retained"
)

func TestPathRows(t *testing.T) {
	layout := Layout{"/r"}
	for i, row := range retained.Section(t, retained.Rows(t, "record"), "keys") {
		b := retained.LooseBinding(row["binding"])
		lease, err := layout.Lease(document.BindingKey(b))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{
			"task":        layout.Task(b),
			"checkpoints": layout.Checkpoints(b),
			"sources":     layout.Originals(b),
			"summaries":   layout.Summaries(b),
			"attempts":    layout.Attempts(b),
			"session":     layout.Session(b),
			"completion":  layout.Completion(b, "operation-1"),
			"publication": layout.Publication(b, "operation-1"),
			"lease":       lease,
		}
		want := retained.Members(row["paths"])
		if len(want) != len(got) {
			t.Fatalf("rows name %d paths", len(want))
		}
		for name, path := range got {
			if path != retained.Text(want[name]) {
				t.Errorf("%d %s: %s want %s", i, name, path, want[name])
			}
		}
	}
}

func TestLeaseRefusesAKeyThatIsNotOne(t *testing.T) {
	for _, key := range []string{"", "..", "a/b", document.BindingKey(retained.LooseBinding(nil))[1:]} {
		if path, err := (Layout{"/r"}).Lease(key); err != leaseKeyInvalid || path != "" {
			t.Errorf("%q: %q %v", key, path, err)
		}
	}
}
