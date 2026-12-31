package folder

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The tables answer what the removed TypeScript answered, code for code, as
// recorded in tests/fixtures/folder-refusal-cases.json, which is frozen.
func TestTheRefusalTablesAreTheDesktopsOwn(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/folder-refusal-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct{ Name, Read, Command, Mutation string }
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	if len(table.Cases) < 30 {
		t.Fatal("rows are missing", len(table.Cases))
	}
	// Decided since: a read that the approval refuses is no failed read.
	unapproved := map[string]bool{"AUTHORITY_CAPABILITY_DENIED": true, "AUTHORITY_PATH_DENIED": true}
	for _, row := range table.Cases {
		want := row.Read
		if unapproved[row.Name] {
			if want != CodeReadFailed {
				t.Fatal("the desktop no longer folds", row.Name, want)
			}
			want = CodeUnavailable
		}
		if got := Reads.Code(row.Name); got != want {
			t.Errorf("read %q: %s, want %s", row.Name, got, want)
		}
		if got := Commands.Code(row.Name); got != row.Command {
			t.Errorf("command %q: %s, the desktop %s", row.Name, got, row.Command)
		}
		if got := Mutations.Code(row.Name); got != row.Mutation {
			t.Errorf("mutation %q: %s, the desktop %s", row.Name, got, row.Mutation)
		}
	}
}

// A code added since the desktop's tables were frozen.
func TestAnEditKeepsTheRefusalOfAReplacement(t *testing.T) {
	if got := Mutations.Code("WORKSPACE_METADATA_NOT_KEPT"); got != "WORKSPACE_METADATA_NOT_KEPT" {
		t.Fatal(got)
	}
}

func TestOnlyAKnownCauseKeepsItsCode(t *testing.T) {
	if got := Causes.Code("AUTHORITY_EXPIRED"); got != "AUTHORITY_EXPIRED" {
		t.Fatal(got)
	}
	if got := Causes.Code("/Users/someone/secret"); got != CodeReadFailed {
		t.Fatal(got)
	}
	if (&domain.FolderFailure{Code: CodeNotFound}).Error() != CodeNotFound {
		t.Fatal("a failure does not name its code")
	}
}

// Whatever the approval's owner refuses a read with, it is not told as a folder
// that could not be read. A failure of the read itself is.
func TestOnlyAFailedReadIsToldAsOne(t *testing.T) {
	for _, code := range []string{
		"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "COMPUTER_APPROVAL_STORE_UNAVAILABLE", "COMPUTER_APPROVAL_NOT_FOUND",
		"COMPUTER_APPROVAL_INVALID", "AUTHORITY_OWNER_MISMATCH", "AUTHORITY_COMPUTER_MISMATCH", "AUTHORITY_EXPIRED",
		"AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_PATH_DENIED",
	} {
		if got := Reads.Code(Causes.Code(code)); got != CodeUnavailable || !Unapproved(code) {
			t.Error(code, got)
		}
	}
	if got := Reads.Code(Causes.Code(CodePathExcluded)); got != CodePathExcluded || Withdraws(got) || !Unapproved(got) {
		t.Error("an excluded path", got)
	}
	for _, code := range []string{"WORKSPACE_HELPER_FAILED", "WORKSPACE_RACE_DETECTED", "WORKSPACE_REQUEST_CANCELLED", CodeReadFailed} {
		if got := Reads.Code(Causes.Code(code)); got != CodeReadFailed || Unapproved(code) {
			t.Error(code, got)
		}
	}
}

func TestOnlyAChangedFolderWithdraws(t *testing.T) {
	for code, want := range map[string]bool{
		CodeRootChanged: true, CodeNotFound: true, CodePathRefused: true, CodeReadFailed: false, "": false,
	} {
		if Withdraws(code) != want {
			t.Error(code)
		}
	}
}

// Every code a failed record may hold, and what the window is answered for it.
// The window's own test reads the same file and records each answer as the
// outcome of the edit.
func TestEveryStoredRefusalHasTheRecordedAnswer(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/stored-edit-refusals.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded map[string]string
	if err := json.Unmarshal(raw, &recorded); err != nil {
		t.Fatal(err)
	}
	for code, want := range recorded {
		if answered := Mutations.Code(code); want != answered {
			t.Errorf("%s is answered %s, recorded %q", code, answered, want)
		}
	}
}

func TestOnlyARefusalNamesItsOwnCode(t *testing.T) {
	refusal, lost := &domain.FolderFailure{Code: "WORKSPACE_NOT_TEXT"}, &domain.FolderFailure{Code: "WORKSPACE_NOT_TEXT", Unknown: true}
	if Disclosed(refusal) != "WORKSPACE_NOT_TEXT" || Disclosed(lost) != CodeReadFailed || Disclosed(errors.New("x")) != CodeReadFailed {
		t.Fatal("disclosed")
	}
	// A list and an inspection keep only the known causes, refused or not.
	if Cause(refusal) != CodeReadFailed || Cause(&domain.FolderFailure{Code: "AUTHORITY_EXPIRED", Unknown: true}) != "AUTHORITY_EXPIRED" {
		t.Fatal("cause")
	}
}

// Only a PublicationRefusal of the publication owner proves that nothing happened.
func TestUnpublishedIsARefusalOnlyOfTheOwnersRefusal(t *testing.T) {
	coded, plain := authority.Fail("AUTHORITY_EXPIRED", "computer-approval"), errors.New("cause")
	uncertain := &domain.PublicationUncertain{Cause: coded}
	for name, row := range map[string]struct {
		err  error
		code string
	}{
		"coded":        {&domain.PublicationRefusal{Cause: coded}, "AUTHORITY_EXPIRED"},
		"without code": {&domain.PublicationRefusal{Cause: plain}, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"uncertain":    {uncertain, ""},
		"classified":   {coded, ""},
		"plain":        {plain, ""},
		"none":         {nil, ""},
	} {
		got := Unpublished(row.err)
		if row.code == "" {
			if got != row.err {
				t.Error(name, "changed", got)
			}
			continue
		}
		var failure *domain.FolderFailure
		if !errors.As(got, &failure) || *failure != (domain.FolderFailure{Code: row.code}) {
			t.Error(name, got)
		}
	}
}
