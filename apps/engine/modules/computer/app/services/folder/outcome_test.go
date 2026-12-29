package folder

import (
	"errors"
	"testing"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestOnlyARefusalNamesItsOwnCode(t *testing.T) {
	refusal, lost := &rules.Failure{Code: "WORKSPACE_NOT_TEXT"}, &rules.Failure{Code: "WORKSPACE_NOT_TEXT", Unknown: true}
	if disclosed(refusal) != "WORKSPACE_NOT_TEXT" || disclosed(lost) != rules.CodeReadFailed || disclosed(errors.New("x")) != rules.CodeReadFailed {
		t.Fatal("disclosed")
	}
	// A list and an inspection keep only the known causes, refused or not.
	if cause(refusal) != rules.CodeReadFailed || cause(&rules.Failure{Code: "AUTHORITY_EXPIRED", Unknown: true}) != "AUTHORITY_EXPIRED" {
		t.Fatal("cause")
	}
}

func TestATimeIsSpelledAsTheFileSpellsIt(t *testing.T) {
	at := time.Date(2026, 10, 4, 12, 0, 0, 5_000_000, time.FixedZone("x", 3*3600))
	if moment(at) != "2026-10-04T09:00:00.005Z" {
		t.Fatal(moment(at))
	}
}
