//go:build darwin || linux

package delivery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAPublisherThatCannotBeReadIsThere(t *testing.T) {
	root, r := updateRoot(t), New()
	if got := r.Publisher(root); got.Baseline.Present || got.Publisher.Present {
		t.Fatalf("%+v", got)
	}
	file := filepath.Join(root, "publisher.json")
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := r.Publisher(root); got.Baseline.Present || !got.Publisher.Present || string(got.Publisher.Data) != "{" {
		t.Fatalf("%+v", got)
	}
	if err := os.WriteFile(filepath.Join(root, "adopted-baseline.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := r.Publisher(root); !got.Baseline.Present || !got.Publisher.Present || got.Publisher.Data != nil {
		t.Errorf("a record that others can read: %+v", got)
	}
	if got := r.Publisher(filepath.Join(root, "none")); got.Baseline.Data != nil || got.Publisher.Data != nil {
		t.Errorf("%+v", got)
	}
}
