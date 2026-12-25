package fence

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func TestOnlyAFailureBeforeTheWriteIsARefusal(t *testing.T) {
	if got := Refused(fs.ErrPermission); failure.Of(got) != failure.Refused || got.Error() != codeFiles || !errors.Is(got, fs.ErrPermission) {
		t.Fatal(got)
	}
	if got := Refused(ErrBusy); got != error(ErrBusy) {
		t.Fatal(got)
	}
	doubt := Doubtful(fs.ErrPermission)
	if failure.Of(doubt) != failure.Unknown || doubt.Error() != codeDoubtful || Refused(doubt) != doubt {
		t.Fatal(doubt)
	}
	kept := Doubtful(ErrShell)
	if failure.Of(kept) != failure.Unknown || kept.Error() != ErrShell.Error() {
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
	if !Marked(Shell("c")) || Recorded(Shell("c")) || !Preserved(History(Shell("c"))) || Marked(History(Shell("c"))) {
		t.Fatal("shell names")
	}
	if Recorded(name+".123.tmp") || Recorded(Admission) || Marked("shell-old") {
		t.Fatal("foreign names")
	}
	if !Reservable("claude-a.b:c_1") || Reservable("") || Reservable("a b") || Reservable(strings.Repeat("a", 161)) {
		t.Fatal("shell identity")
	}
}

func TestARecordBoundsItsIdentitiesInUTF16Units(t *testing.T) {
	record := Record{Operation: Operation{ID: strings.Repeat("a", 160), Task: "t"}, RaisedAt: "now"}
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
