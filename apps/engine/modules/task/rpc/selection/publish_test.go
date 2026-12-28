package selection

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestPublishedIsTheReadAlone(t *testing.T) {
	published := Published()
	const read = "task.codex.selected.read"
	if required, ok := published[read]; len(published) != 1 || !ok || required != nil || !wire.KnownMethod(read) || wire.RequiresOperationID(read) {
		t.Fatal("a read is not published alone", published)
	}
}
