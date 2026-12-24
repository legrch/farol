package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestDigestRows(t *testing.T) {
	document := rows(t, "value")
	for _, row := range section(t, document, "texts") {
		if row["refused"] == true {
			continue
		}
		if got := Digest(parsed(t, row["input"])); got != str(row["digest"]) {
			t.Errorf("%q: %s", row["input"], got)
		}
	}
}

func TestKeyRows(t *testing.T) {
	for i, row := range section(t, rows(t, "record"), "keys") {
		binding := looseBinding(row["binding"])
		for name, got := range map[string]string{
			"session":    BindingKey(binding),
			"boundary":   BoundaryKey(session.CanonicalHistory, binding.OwnerID),
			"checkpoint": CheckpointKey(binding.TaskID),
		} {
			if got != str(row[name]) {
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
