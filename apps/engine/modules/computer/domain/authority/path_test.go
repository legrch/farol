package authority

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestRelativeCwd(t *testing.T) {
	for value, want := range map[string]bool{
		".":        true,
		"src":      true,
		"src/lib":  true,
		"a b":      true,
		"":         false,
		"/src":     false,
		"src/":     false,
		"src//lib": false,
		"./src":    false,
		"src/..":   false,
		"..":       false,
		"src\\lib": false,
		"src\x00":  false,
		"src\n":    false,
		"src\r":    false,
		"src\t":    false,
		"src\x01":  false,
		"src\x7f":  false,
	} {
		if got := RelativeCwd(value); got != want {
			t.Errorf("%q: got %v", value, got)
		}
	}
}

func TestTargetNamesOnlyAPathUnderItsRoot(t *testing.T) {
	for _, tc := range []struct {
		root     string
		relative string
		want     string
		valid    bool
	}{
		{"/work", ".", "/work", true}, {"/work", "a/b", "/work/a/b", true}, {"/", "a", "/a", true},
		{"work", "a", "", false}, {"/work", "", "", false}, {"/work", "/a", "", false}, {"/work", "a/../b", "", false},
		{"/work", "a//b", "", false}, {"/work", "a/", "", false}, {"/work", "a\\b", "", false}, {"/work", "a\nb", "", false},
		{"/work", "a\x7f", "", false}, {"/work", "\xff", "", false}, {"/work", strings.Repeat("😀", 2049), "", false},
	} {
		if got, valid := Target(tc.root, tc.relative); got != tc.want || valid != tc.valid {
			t.Errorf("%q under %q: %q %v", tc.relative, tc.root, got, valid)
		}
	}
}

func TestConfinementKeepsRestrictionsRelativeAndRefusesInOrder(t *testing.T) {
	scope := Scope{
		WorkspaceID: "work",
		Root:        "/work",
		Mode:        Exact,
		Paths:       []string{"/work", "/work/readme"},
	}
	participant := Participant{}
	participant.Grant.FilePolicy = RootScopedFiles
	participant.Grant.ExcludedPaths = []Exclusion{{
		WorkspaceID: "work",
		Path:        "/work/private",
	}, {
		WorkspaceID: "other",
		Path:        "/work/foreign",
	}}
	approval := Approval{
		FilePolicy: RootScopedFiles,
		Workspaces: []ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/work",
		}},
		ExcludedPaths: []Exclusion{{
			WorkspaceID: "work",
			Path:        "/WORK/cache",
		}, {
			WorkspaceID: "work",
			Path:        "/work/private",
		}, {
			WorkspaceID: "work",
			Path:        "/work",
		}},
	}
	denied, exact, err := Confinement(scope, participant, approval)
	if err != nil || !slices.Equal(denied, []string{"private", "cache"}) || !slices.Equal(exact, []string{".", "readme"}) {
		t.Fatal(denied, exact, err)
	}
	if _, exact, err := Confinement(Scope{
		WorkspaceID: "work",
		Root:        "/work",
		Mode:        Subtree,
	}, participant, approval); err != nil || exact != nil {
		t.Fatal("a subtree names no files", exact, err)
	}
	refused := func(scope Scope, a Approval, code, source string) {
		t.Helper()
		var failure *domain.AuthorityFailure
		if _, _, err := Confinement(scope, participant, a); !errors.As(err, &failure) || failure.Code != code || failure.Source != source {
			t.Fatal(err, code, source)
		}
	}
	refused(Scope{
		WorkspaceID: "work",
		Root:        "/work",
		Mode:        Exact,
		Paths:       []string{"/outside"},
	}, approval, "AUTHORITY_PATH_DENIED", "task-grant")
	refused(Scope{WorkspaceID: "missing"}, approval, "AUTHORITY_PATH_DENIED", "computer-approval")
	approval.FilePolicy = LegacyProtectedFiles
	refused(Scope{WorkspaceID: "missing"}, approval, "AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
}
