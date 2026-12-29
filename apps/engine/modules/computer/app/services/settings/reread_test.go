package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// A reread is the file as it now stands and neither writes nor publishes.
func TestARereadReadsTheFileAndServesNothing(t *testing.T) {
	s, w := open(t, verified(t))
	unreadBack(t, s, w, 2)
	w.loads = 1
	read := func() *document.Object {
		got, err := s.Reread(t.Context(), RereadQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return got.Document
	}
	if read() != nil {
		t.Fatal("a file that cannot be read gave a document")
	}
	if !excludes(read()) || w.order() != "" || w.served {
		t.Fatal("not the file, or something was served")
	}
	s.lose()
	if read() != nil {
		t.Fatal("a lost writer reads nothing")
	}
}
