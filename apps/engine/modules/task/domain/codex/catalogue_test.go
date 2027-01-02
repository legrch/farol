package codex

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestDefaultModelIsTheOneVisibleMarkedRow(t *testing.T) {
	first, marked := RuntimeModel{Model: "first"}, RuntimeModel{
		Model:   "marked",
		Default: true,
	}
	hidden := RuntimeModel{
		Model:   "hidden",
		Default: true,
		Hidden:  true,
	}
	got, err := DefaultModel([]RuntimeModel{first, hidden, marked})
	if err != nil || got.Model != "marked" {
		t.Fatal(got, err)
	}
	for name, models := range map[string][]RuntimeModel{
		"no list":     nil,
		"none marked": {first},
		"two marked": {marked, first, {
			Model:   "too",
			Default: true,
		}},
		"a hidden one": {first, hidden},
	} {
		if got, err := DefaultModel(models); !errors.Is(err, domain.ErrAgentModel) || got.Model != "" {
			t.Error(name, got, err)
		}
	}
}
