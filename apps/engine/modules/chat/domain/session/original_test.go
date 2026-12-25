package session

import "testing"

// The variants are written into the original's record and into the replay.
func TestOriginalVariantNames(t *testing.T) {
	if ReplacementHistory != "unary_replacement_history" || CompactionItem != "streamed_compaction_item" {
		t.Error(ReplacementHistory, CompactionItem)
	}
}
