package document

import (
	"testing"

	"github.com/legrch/farol/tests/support/retained"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestDigestRows(t *testing.T) {
	document := retained.Rows(t, "value")
	for _, row := range retained.Section(t, document, "texts") {
		if row["refused"] == true {
			continue
		}
		if got := Digest(retained.Parsed(t, row["input"])); got != retained.Text(row["digest"]) {
			t.Errorf("%q: %s", row["input"], got)
		}
	}
}

func TestKeyRows(t *testing.T) {
	for i, row := range retained.Section(t, retained.Rows(t, "record"), "keys") {
		binding := retained.LooseBinding(row["binding"])
		for name, got := range map[string]string{
			"session":    BindingKey(binding),
			"boundary":   BoundaryKey(session.CanonicalHistory, binding.OwnerID),
			"checkpoint": CheckpointKey(binding.TaskID),
		} {
			if got != retained.Text(row[name]) {
				t.Errorf("%d %s: %s want %s", i, name, got, row[name])
			}
		}
		changed := binding
		changed.ProviderProfileID, changed.ModelID, changed.Mode = "x", "x", "x"
		if BindingKey(changed) != BindingKey(binding) {
			t.Errorf("%d: the provider selection is not part of the key", i)
		}
	}
}
