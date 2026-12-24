package scratch

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
)

func TestSelectedServesThePortOverTheOriginalResource(t *testing.T) {
	d := newDouble()
	resource := NewWith("/app/tmp", d)
	selected := Selected{Resource: resource}
	root, err := selected.Open(context.Background())
	if err != nil || root != (store.SelectedScratch{Path: resource.Retention().Child.Path, Device: 7, Inode: 4}) || root.Path == "" {
		t.Fatal("qualified path was not served", root, err)
	}
	if err := selected.Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true}); err != nil || !resource.Retention().Released {
		t.Fatal("original pins were not released", err)
	}
}

func TestSelectedNeedsBothOriginalJoins(t *testing.T) {
	for _, joins := range []store.SelectedJoins{{OriginalClientExit: true}, {ReadHandlersDrained: true}} {
		d := newDouble()
		resource := NewWith("/app/tmp", d)
		selected := Selected{Resource: resource}
		if _, err := selected.Open(context.Background()); err != nil {
			t.Fatal(err)
		}
		requireCode(t, selected.Close(context.Background(), joins), JoinMissing)
		if resource.Retention().Released || len(d.closed) != 0 {
			t.Fatal("unjoined pins closed", joins)
		}
	}
}

func TestSelectedDisclosesNoPathForAFailedOpening(t *testing.T) {
	d := newDouble()
	d.fail = "mkdir"
	root, err := Selected{Resource: NewWith("/app/tmp", d)}.Open(context.Background())
	requireCode(t, err, Unavailable)
	if root != (store.SelectedScratch{}) {
		t.Fatal("failed opening disclosed a path", root)
	}
}
