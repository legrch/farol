package log

import (
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestAWriterWithoutAnIDCannotOpenTheLog(t *testing.T) {
	cause := errors.New("no writer ID")
	entry := New(Deps{IDs: &names{err: cause}})
	journal, err := entry.Open(t.Context(), clientport.LogOpenParams{})
	if journal != nil || !errors.Is(err, cause) {
		t.Fatal(journal, err)
	}
}
