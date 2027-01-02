package settings

import (
	"context"
	"testing"
)

func TestAttachOnceAndShowWhyNothingIsShown(t *testing.T) {
	s := New(Deps{
		Documents: &world{},
		History:   &world{},
	})
	shown := s.Snapshot(context.Background())
	if shown.Document != nil || shown.Error != "SETTINGS_READ_FAILED" {
		t.Fatal(shown)
	}
	s, w := open(t, verified(t))
	if s.Attach(w) || New(Deps{
		Documents: &world{},
		History:   &world{},
	}).Attach(nil) {
		t.Fatal("a second authority, or none, was bound")
	}
	if shown = s.Snapshot(context.Background()); shown.Document.Text("computer.computerId") != computerID {
		t.Fatal(shown)
	}
}
