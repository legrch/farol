package lifecycle

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

func TestClassification(t *testing.T) {
	if got := Refused(fs.ErrPermission); failure.Of(got) != failure.Refused || got.Error() != codeFiles {
		t.Fatal(got)
	}
	doubt := Doubtful(ErrReused)
	if failure.Of(doubt) != failure.Unknown || doubt.Error() != ErrReused.Error() || Refused(doubt) != doubt {
		t.Fatal(doubt)
	}
	if got := Doubtful(fs.ErrPermission); got.Error() != codeDoubtful || failure.Of(got) != failure.Unknown {
		t.Fatal(got)
	}
	held := Unverified(fs.ErrPermission)
	if !errors.Is(held, ErrMember) || !errors.Is(held, fs.ErrPermission) || failure.Of(held) != failure.Refused || held.Error() != ErrMember.Error() {
		t.Fatal(held)
	}
	if Refused(nil) != nil || Doubtful(nil) != nil {
		t.Fatal("success classified")
	}
}

func TestRevocations(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	var got []string
	revoke := func(prepared, revoked string) error {
		got = append(got, prepared, revoked)
		return nil
	}
	err := Revocations([]string{Lock, Prepared(a), Revoked(b), "prepared-old", Prepared(b)}, revoke)
	if !errors.Is(err, ErrMarker) || !slices.Equal(got, []string{Prepared(a), Revoked(a)}) {
		t.Fatal(err, got)
	}
	if err := Revocations([]string{Prepared(a)}, func(string, string) error { return fs.ErrPermission }); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
}

func TestWhatTheEntriesAllow(t *testing.T) {
	id := "11111111-1111-4111-8111-111111111111"
	members, err := Members([]string{Stopping, Instance(id)})
	if err != nil || !slices.Equal(members, []string{Instance(id)}) {
		t.Fatal(members, err)
	}
	if _, err := Members([]string{"active-old"}); !errors.Is(err, ErrMarker) {
		t.Fatal(err)
	}
	if err := Settled([]string{"retired-" + id, Stopping}); err != nil {
		t.Fatal(err)
	}
	if err := Settled([]string{"reconciling-" + id}); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	if err := Clean([]string{"admission.lock", "unresolved-shell-x.json"}); err != nil {
		t.Fatal(err)
	}
	if err := Clean([]string{"shell-x"}); !errors.Is(err, ErrShell) {
		t.Fatal(err)
	}
	if !Digest(strings.Repeat("0", 64)) || Digest(strings.Repeat("A", 64)) || Digest("a") {
		t.Fatal("digest")
	}
}

func TestOnlyAStopStandsCutShort(t *testing.T) {
	for _, content := range []string{"", "1", "1\n"} {
		if !Stands(Stopping, content) {
			t.Errorf("a Stop holding %q does not stand", content)
		}
		for _, name := range []string{Prepared("a"), Revoked("a"), Instance("a")} {
			if Stands(name, content) != (content == Content) {
				t.Errorf("%s holding %q", name, content)
			}
		}
	}
	for _, content := range []string{"2", "\n", "1\n\n", "1 "} {
		if Stands(Stopping, content) {
			t.Errorf("a Stop holding %q stands", content)
		}
	}
}
