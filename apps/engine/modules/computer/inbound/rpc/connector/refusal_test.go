package connector

import (
	"errors"
	"testing"

	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// A workspace refusal keeps its code, an unconfirmed proof stays unknown and
// every other result keeps the shared mapping.
func TestVerificationOutcomeTable(t *testing.T) {
	for name, tc := range map[string]struct {
		err          error
		status, code string
	}{
		"workspace":    {workspacect.StoreUnavailable(), "refused", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"unknown root": {&publicationsvc.Uncertain{Cause: workspacect.StoreUnavailable()}, "refused", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"unconfirmed":  {authority.Fail("COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED", "computer-policy"), "unknown", "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED"},
		"policy":       {authority.Fail("AUTHORITY_EXPIRED", "task-grant"), "refused", "AUTHORITY_EXPIRED"},
	} {
		out, err := verificationRefusal(tc.err)
		if err != nil || out.Status != tc.status || out.Code != tc.code || len(out.Data) != 0 {
			t.Fatal(name, out, err)
		}
	}
	for name, raw := range map[string]error{
		"unclassified": errors.New("unclassified"),
		// The renewal in the same call may have been stored: its cause, however
		// well known, says nothing of that.
		"uncertain renewal": &publicationsvc.Uncertain{Cause: workspacect.StoreUnavailable(), Claimed: true},
		"uncertain policy":  &publicationsvc.Uncertain{Cause: authority.Fail("AUTHORITY_EXPIRED", "task-grant"), Claimed: true},
	} {
		if out, err := verificationRefusal(raw); out != nil || err != raw {
			t.Fatal(name, out, err)
		}
	}
	if out, err := verificationRefusal(errRequest); err != nil || out.Code != "invalid_ingress_request" {
		t.Fatal("request", out, err)
	}
}

// The health and the polling name no code of a folder: the session's own refusal
// is a lost result there.
func TestAnObservationKeepsTheSharedMapping(t *testing.T) {
	for _, lost := range []error{workspacect.StoreUnavailable(), errors.New("unclassified")} {
		if out, err := refusal(lost); out != nil || err != lost {
			t.Fatal(out, err)
		}
	}
	out, err := refusal(errRequest)
	requireInvalid(t, "request", out, err)
}
