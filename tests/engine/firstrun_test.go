//go:build darwin || linux

package engine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A first run over an empty state directory writes the default settings and
// publishes them; a second start reads the same bytes and writes none.
func TestFirstRunWritesTheDefaultSettingsOnce(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	file := filepath.Join(fx.state, "config.json")

	first := fx.start(t)
	info, err := os.Lstat(file)
	must(t, err)
	if info.Mode() != 0600 {
		t.Fatalf("settings mode: %v", info.Mode())
	}
	written, err := os.ReadFile(file)
	must(t, err)
	state, shown := first.publish("publish-1")
	// An empty selection is published: it grants no folder.
	if state.Served != "empty" || state.Publication == nil {
		t.Fatalf("published default: %s %+v", state.Served, state.Publication)
	}
	var document struct {
		Schema   float64
		Revision float64
		Computer struct {
			ComputerID string
			Commands   string
			Workspaces []any
		}
	}
	must(t, json.Unmarshal(shown, &document))
	if document.Schema != 1 || document.Revision != 1 || document.Computer.ComputerID != computerID ||
		document.Computer.Commands != "none" || len(document.Computer.Workspaces) != 0 {
		t.Fatalf("default document: %s", shown)
	}
	first.stop(t)

	second := fx.start(t)
	_, again := second.publish("publish-1")
	if !bytes.Equal(shown, again) {
		t.Fatalf("the second start shows another document:\n%s\n%s", shown, again)
	}
	kept, err := os.ReadFile(file)
	must(t, err)
	if !bytes.Equal(written, kept) {
		t.Fatalf("the second start rewrote the settings:\n%s\n%s", written, kept)
	}
}
