package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func TestReadAuthorizationUsesCurrentGrantWithoutNativeRead(t *testing.T) {
	contract, native, access, body := readContractFixture(t)
	method := ReadAuthorization(only(contract))
	if out := invokeRead(t, method, body); out.Status != "ok" || native.calls != 0 {
		t.Fatalf("authorization did not remain policy-only: %+v", out)
	}
	access.RevokeParticipant("participant")
	if out := invokeRead(t, method, body); out.Status != "refused" || native.calls != 0 {
		t.Fatalf("revoked authority disclosed: %+v", out)
	}
}

func TestReadAuthorizationKeepsRefusedUnavailableAndUnknownApart(t *testing.T) {
	_, native, _, body := readContractFixture(t)
	whole, _ := json.Marshal(body)
	body.Range = &wire.ComputerReadRange{Offset: "0", Length: 4}
	part, _ := json.Marshal(body)
	answers := func(err error) workspacect.Factory[workspacect.ReadRequest] {
		return func(context.Context, workspacect.ReadRequest) (*workspacect.Contract, error) { return nil, err }
	}
	const invalid = `{"code":"invalid_read_request","source":"transport","retry":"never"}`
	for name, tc := range map[string]struct {
		body    string
		resolve workspacect.Factory[workspacect.ReadRequest]
		want    recorded
	}{
		"a part of a file": {string(part), answers(nil), recorded{"refused", "invalid_read_request", invalid}},
		"another body":     {"{}", answers(nil), recorded{"refused", "invalid_read_request", invalid}},
		"no factory":       {string(whole), nil, recorded{Status: "unavailable", Code: "capability_unavailable"}},
		"no owner":         {string(whole), answers(nil), recorded{Status: "unavailable", Code: "capability_unavailable"}},
		"no answer":        {string(whole), answers(errors.New("no answer")), recorded{Status: "unknown"}},
		"refused": {string(whole), answers(refuses("AUTHORITY_EXPIRED", "task-grant")()),
			recorded{"refused", "AUTHORITY_EXPIRED", `{"request":` + string(whole) + `,"code":"AUTHORITY_EXPIRED","source":"task-grant","retry":"never"}`}},
		"may be repeated": {string(whole), answers(&workspacect.Failure{Code: "AUTHORITY_EXPIRED", Source: "task-grant", Retry: "later"}), recorded{Status: "unknown"}},
	} {
		out, err := ReadAuthorization(tc.resolve).Handle(context.Background(), desktop.Request{RequestID: "r", Body: json.RawMessage(tc.body)})
		if got := outcome(t, out, err); got != tc.want || native.calls != 0 {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
}
