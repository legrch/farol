package settings

import (
	"bytes"
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestAWriteWhoseReadbackFailedShowsTheFile(t *testing.T) {
	s, w := open(t, verified(t))
	w.loads = 1
	got := change(t, s, excluding("/a/b"))
	outcome(t, got, Unknown, "SETTINGS_WRITE_FAILED")
	if got.Document.Count("revision") != 2 {
		t.Fatal("the reload was not adopted")
	}
}

func TestClaudeSaveKeepsThePublication(t *testing.T) {
	before := finished(t)
	s, w := open(t, before)
	ctx := t.Context()
	live := s.Publish(ctx, Left{})
	served := live.Served
	if !w.served || served.Publication == nil {
		t.Fatal("no publication")
	}
	published := w.published
	after := s.Snapshot(ctx).Sequence
	got := s.Ask(ctx, claudeSave(before.Count("revision"), true, "workspace"))
	outcome(t, got, Done, "")
	timeout, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	seen := s.Watch(timeout, after)
	if seen.Sequence <= after || !document.Same(seen.Document, w.file) || !reflect.DeepEqual(served, seen.Served) {
		t.Fatal("watch did not carry the existing publication with the save")
	}
	same, err := settings.SameApproval(before, w.file)
	if err != nil || !same || !bytes.Equal(document.Compact(settings.TaskFacts(before)), document.Compact(settings.TaskFacts(w.file))) {
		t.Fatal("approval or tasks moved", err)
	}
	if !reflect.DeepEqual(served, s.Snapshot(ctx).Served) || w.published != published || got.Withheld || !w.mark.held.None() {
		t.Fatal("publication moved", w.order())
	}
	restored := w.file.Without("connectors.claude").With("revision", before.Count("revision"))
	if !document.Same(before, restored) {
		t.Fatal("other settings changed")
	}
}
