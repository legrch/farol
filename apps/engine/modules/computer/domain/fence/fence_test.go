package fence

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestOnlyAFailureBeforeTheWriteIsARefusal(t *testing.T) {
	if got := Refused(fs.ErrPermission); failure.Of(got) != failure.Refused || got.Error() != codeFiles || !errors.Is(got, fs.ErrPermission) {
		t.Fatal(got)
	}
	if got := Refused(domain.ErrFenceBusy); got != error(domain.ErrFenceBusy) {
		t.Fatal(got)
	}
	doubt := Doubtful(fs.ErrPermission)
	if failure.Of(doubt) != failure.Unknown || doubt.Error() != codeDoubtful || Refused(doubt) != doubt {
		t.Fatal(doubt)
	}
	kept := Doubtful(domain.ErrFenceShell)
	if failure.Of(kept) != failure.Unknown || kept.Error() != domain.ErrFenceShell.Error() {
		t.Fatal(kept)
	}
	if Refused(nil) != nil || Doubtful(nil) != nil {
		t.Fatal("success classified")
	}
}

// The name is what the TypeScript gives the same operation.
func TestNamesAndKinds(t *testing.T) {
	const digest = "2a57db3c1cd9cbbc19ba2b8a45d9a1cbd2b3bd8db1ff1e3e26b5b4e15d2ab8a1"
	name := Name("op-1")
	if len(name) != len(digest)+5 || !Recorded(name) || Marked(name) || Preserved(name) {
		t.Fatal(name)
	}
	if !Marked(shellMarker("c")) || Recorded(shellMarker("c")) || !Preserved(History(shellMarker("c"))) || Marked(History(shellMarker("c"))) {
		t.Fatal("shell names")
	}
	if Recorded(name+".123.tmp") || Recorded(Admission) || Marked("shell-old") {
		t.Fatal("foreign names")
	}
}

func TestARecordBoundsItsIdentitiesInUTF16Units(t *testing.T) {
	record := Record{
		Operation: Operation{
			ID:   strings.Repeat("a", 160),
			Task: "t",
		},
		RaisedAt: "now",
	}
	if !record.Valid() {
		t.Fatal("bound")
	}
	record.ID = strings.Repeat("😀", 81)
	if record.Valid() {
		t.Fatal("two units a rune")
	}
	record.ID = ""
	if record.Valid() {
		t.Fatal("empty")
	}
}

// shellMarker is the marker file an earlier version wrote for a shell command.
func shellMarker(operation string) string { return "shell-" + Name(operation) }
