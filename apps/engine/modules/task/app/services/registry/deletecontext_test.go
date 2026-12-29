package registry

import (
	"errors"
	"slices"
	"testing"
)

func TestOnlyTheContextOfATaskThatIsGoneIsDeleted(t *testing.T) {
	w, kept := keeping(t, 1)
	held := w.recovered().Tasks[0].ID
	if _, err := w.s.DeleteContext(background, DeleteContextCommand{ID: held}); !errors.Is(err, ErrRetained) || len(kept.deleted) != 0 {
		t.Fatal(err, kept.deleted)
	}
	got := must[*DeleteContextResult](t)(w.s.DeleteContext(background, DeleteContextCommand{ID: "gone"}))
	kept.err = errors.New("disk")
	failed := must[*DeleteContextResult](t)(w.s.DeleteContext(background, DeleteContextCommand{ID: "gone"}))
	if !got.Deleted || failed.Deleted || !slices.Equal(kept.deleted, []string{"gone", "gone"}) {
		t.Fatal(got, failed, kept.deleted)
	}
	// Without a registry that was read, nothing proves a task gone.
	if _, err := fresh(t).s.DeleteContext(background, DeleteContextCommand{ID: "gone"}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	// Without anything that keeps contexts, none is deleted.
	if got := must[*DeleteContextResult](t)(opened(t).s.DeleteContext(background, DeleteContextCommand{ID: "gone"})); got.Deleted {
		t.Fatal("deleted")
	}
}
