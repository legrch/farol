package workspace

import (
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestClassifiedFailureRetainsProvenanceAndNeverRetry(t *testing.T) {
	err := Disclosed(&domain.AuthorityFailure{Code: "AUTHORITY_PATH_DENIED", Source: "owner-restriction", Retry: "later"})
	var out *domain.WorkspaceFailure
	if !errors.As(err, &out) || out.Code != "AUTHORITY_PATH_DENIED" || out.Source != "owner-restriction" || out.Retry != "never" {
		t.Fatalf("wrong classification %v", err)
	}
}
func TestUnknownNativeErrorAndPrivateDiagnosticsCannotEscape(t *testing.T) {
	for _, err := range []error{errors.New("private raw path or environment"), &domain.AuthorityFailure{Code: "PRIVATE_NATIVE_DETAIL", Source: "native-workspace"}, &domain.AuthorityFailure{Code: "WORKSPACE_NOT_FOUND", Source: "private-setting"}, nil} {
		converted := Disclosed(err)
		var out *domain.WorkspaceFailure
		if !errors.As(converted, &out) || out.Code != "WORKSPACE_HELPER_FAILED" || out.Source != "native-workspace" || out.Retry != "never" {
			t.Fatalf("unsafe error %v", converted)
		}
	}
}

func TestPathDiagnosticAllowsOnlyBoundedPairs(t *testing.T) {
	for _, tc := range []struct{ code, source, stage, reason, wantStage, wantReason string }{
		{"WORKSPACE_PATH_REFUSED", "native-workspace", "policy", "policy_denied", "policy", "policy_denied"},
		{"WORKSPACE_PATH_REFUSED", "native-workspace", "target", "hardlink_not_supported", "target", "hardlink_not_supported"},
		{"WORKSPACE_PATH_REFUSED", "native-workspace", "target", "/private/secret", "", ""},
		{"WORKSPACE_PATH_REFUSED", "native-workspace", "policy", "unsafe_root", "", ""},
		{"WORKSPACE_PATH_REFUSED", "task-grant", "policy", "policy_denied", "", ""},
		{"WORKSPACE_NOT_FOUND", "native-workspace", "policy", "policy_denied", "", ""},
	} {
		out := Disclosed(&domain.AuthorityFailure{Code: tc.code, Source: tc.source, Stage: tc.stage, Reason: tc.reason}).(*domain.WorkspaceFailure)
		if out.Stage != tc.wantStage || out.Reason != tc.wantReason || out.Retry != "never" {
			t.Fatalf("unsafe or lost diagnostic: %+v", out)
		}
	}
}

func TestStoreUnavailableNamesTheStoreAndNeverRetry(t *testing.T) {
	var out *domain.WorkspaceFailure
	if err := Unavailable(); !errors.As(err, &out) || *out != (domain.WorkspaceFailure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Source: "authority-store", Retry: "never"}) {
		t.Fatalf("wrong store failure %#v", out)
	}
	if Unavailable() == Unavailable() {
		t.Fatal("each failure must be its own value")
	}
}

func TestRefusalIsTheBoundaryFailure(t *testing.T) {
	var out *domain.WorkspaceFailure
	if err := Disclosed(authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace")); !errors.As(err, &out) || *out != (domain.WorkspaceFailure{Code: "WORKSPACE_ROOT_CHANGED", Source: "native-workspace", Retry: "never"}) {
		t.Fatal(err)
	}
	if err := Disclosed(errors.New("private")); !errors.As(err, &out) || out.Code != "WORKSPACE_HELPER_FAILED" {
		t.Fatal(err)
	}
}

func TestARefusalIsReallowlisted(t *testing.T) {
	for _, tc := range []struct {
		code, source, stage, reason string
		want                        domain.WorkspaceFailure
	}{
		{"WORKSPACE_PATH_REFUSED", "native-workspace", "root", "unsafe_root", domain.WorkspaceFailure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace", Stage: "root", Reason: "unsafe_root"}},
		{"WORKSPACE_PATH_REFUSED", "native-workspace", "root", "/private", domain.WorkspaceFailure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace"}},
		{"PRIVATE_CODE", "native-workspace", "root", "unsafe_root", domain.WorkspaceFailure{Code: "WORKSPACE_HELPER_FAILED", Source: "native-workspace"}},
		{"WORKSPACE_NOT_FOUND", "a private source", "", "", domain.WorkspaceFailure{Code: "WORKSPACE_HELPER_FAILED", Source: "native-workspace"}},
	} {
		tc.want.Retry = "never"
		if got := DisclosedRefusal(tc.code, tc.source, tc.stage, tc.reason); *got != tc.want {
			t.Errorf("%s from %s: %+v", tc.code, tc.source, got)
		}
	}
}

func TestOnlyASearchDisclosesItsTimeout(t *testing.T) {
	timeout := authority.Fail("WORKSPACE_SEARCH_TIMEOUT", "native-workspace")
	for name, tc := range map[string]struct{ got, want error }{
		"search":         {DisclosedSearch(timeout), &domain.WorkspaceFailure{Code: "WORKSPACE_SEARCH_TIMEOUT", Source: "native-workspace", Retry: "never"}},
		"another source": {DisclosedSearch(authority.Fail("WORKSPACE_SEARCH_TIMEOUT", "contract")), Disclosed(authority.Fail("WORKSPACE_SEARCH_TIMEOUT", "contract"))},
		"another call":   {Disclosed(timeout), Disclosed(errors.New("unclassified"))},
		"contract":       {ContractInvalid(), &domain.WorkspaceFailure{Code: "COMPUTER_CONTRACT_INVALID", Source: "contract", Retry: "never"}},
	} {
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Error(name, tc.got)
		}
	}
}

func TestRouteFailureStaysInTheWorkspaceVocabulary(t *testing.T) {
	cause := errors.New("unclassified")
	if RouteFailure(cause) != cause {
		t.Fatal("unclassified failure was reclassified")
	}
	for _, tc := range []struct{ code, source, wantSource string }{
		{"COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "approval-refresh", "authority-store"},
		{"AUTHORITY_EXPIRED", "task-grant", "task-grant"},
	} {
		var classified *domain.WorkspaceFailure
		if !errors.As(RouteFailure(authority.Fail(tc.code, tc.source)), &classified) || classified.Code != tc.code || classified.Source != tc.wantSource || classified.Retry != "never" {
			t.Fatal(tc, classified)
		}
	}
	withdrawn := RouteFailure(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner"))
	var classified, unavailable *domain.WorkspaceFailure
	if !errors.As(withdrawn, &classified) || !errors.As(Unavailable(), &unavailable) || *classified != *unavailable {
		t.Fatal("connector withdrawal", withdrawn)
	}
}

func TestNoRouteKeepsTheRefusalForInProcessReaders(t *testing.T) {
	err := NoRoute(Unavailable().(*domain.WorkspaceFailure))
	var result *failure.Error
	var refusal *domain.WorkspaceFailure
	if !errors.As(err, &result) || result.Kind() != failure.Unavailable || result.Code() != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || !errors.As(err, &refusal) || *refusal != *Unavailable().(*domain.WorkspaceFailure) {
		t.Fatal(err)
	}
}
