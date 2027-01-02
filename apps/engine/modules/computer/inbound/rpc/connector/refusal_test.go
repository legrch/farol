package connector

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// A workspace refusal keeps its code and every other result keeps the shared
// mapping.
func TestObservationOutcomeTable(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		status string
		code   string
	}{
		"workspace":    {workspace.Unavailable(), "refused", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"unknown root": {&domain.PublicationUncertain{Cause: workspace.Unavailable()}, "refused", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"policy":       {authority.Fail("AUTHORITY_EXPIRED", "task-grant"), "refused", "AUTHORITY_EXPIRED"},
	} {
		out, err := observationRefusal(tc.err)
		if err != nil || out.Status != tc.status || out.Code != tc.code || len(out.Data) != 0 {
			t.Fatal(name, out, err)
		}
	}
	for name, raw := range map[string]error{
		"unclassified": errors.New("unclassified"),
		// The renewal in the same call may have been stored: its cause, however
		// well known, says nothing of that.
		"uncertain renewal": &domain.PublicationUncertain{
			Cause:   workspace.Unavailable(),
			Claimed: true,
		},
		"uncertain policy": &domain.PublicationUncertain{
			Cause:   authority.Fail("AUTHORITY_EXPIRED", "task-grant"),
			Claimed: true,
		},
	} {
		if out, err := observationRefusal(raw); out != nil || err != raw {
			t.Fatal(name, out, err)
		}
	}
	if out, err := observationRefusal(errRequest); err != nil || out.Code != "invalid_ingress_request" {
		t.Fatal("request", out, err)
	}
}

// The health and the polling name no code of a folder: the session's own refusal
// is a lost result there.
func TestAnObservationKeepsTheSharedMapping(t *testing.T) {
	for _, lost := range []error{workspace.Unavailable(), errors.New("unclassified")} {
		if out, err := refusal(lost); out != nil || err != lost {
			t.Fatal(out, err)
		}
	}
	out, err := refusal(errRequest)
	requireInvalid(t, "request", out, err)
}
