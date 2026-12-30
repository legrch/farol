package response

import "testing"

func TestConnection(t *testing.T) {
	const binding = `"binding":{"profileId":"p","connectorGeneration":"1"}`
	at := func(data string) Verdict { return Connection(call(t, "", `{}`), ok(t, data), "A", every) }
	verdicts(t, cases{
		"a connection":           {at(`{` + binding + `}`), "ok"},
		"another connection":     {at(`{"binding":{"profileId":"p","connectorGeneration":"2"}}`), "unknown " + crossedVerification},
		"unavailable, no reason": {Connection(Call{}, Reply{Status: "unavailable"}, "A", every), "unavailable connector_verification_unavailable"},
		"no data":                {Connection(Call{}, Reply{Status: "ok"}, "A", every), "unknown " + invalidVerification},
	})
}
