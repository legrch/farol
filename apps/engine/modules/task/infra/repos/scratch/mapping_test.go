package scratch

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

func TestSelectedServesThePortOverTheOriginalResource(t *testing.T) {
	d := newDouble()
	resource := NewWith("/app/tmp", d)
	selected := Selected{Resource: resource}
	root, err := selected.OpenScratch(context.Background())
	if err != nil || root != (repoport.Scratch{
		Path:   resource.owner.retained.Child.Path,
		Device: 7,
		Inode:  4,
	}) || root.Path == "" {
		t.Fatal("qualified path was not served", root, err)
	}
	if err := selected.CloseScratch(context.Background(), repoport.ScratchJoins{
		ClientsExited: true,
		CallsReturned: true,
	}); err != nil || !resource.owner.retained.Released {
		t.Fatal("original pins were not released", err)
	}
}

func TestSelectedNeedsBothOriginalJoins(t *testing.T) {
	for _, joins := range []repoport.ScratchJoins{{ClientsExited: true}, {CallsReturned: true}} {
		d := newDouble()
		resource := NewWith("/app/tmp", d)
		selected := Selected{Resource: resource}
		if _, err := selected.OpenScratch(context.Background()); err != nil {
			t.Fatal(err)
		}
		requireCode(t, selected.CloseScratch(context.Background(), joins), JoinMissing)
		if resource.owner.retained.Released || len(d.closed) != 0 {
			t.Fatal("unjoined pins closed", joins)
		}
	}
}

func TestSelectedDisclosesNoPathForAFailedOpening(t *testing.T) {
	d := newDouble()
	d.fail = "mkdir"
	root, err := Selected{Resource: NewWith("/app/tmp", d)}.OpenScratch(context.Background())
	requireCode(t, err, Unavailable)
	if root != (repoport.Scratch{}) {
		t.Fatal("failed opening disclosed a path", root)
	}
}
