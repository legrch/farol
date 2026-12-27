package response

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestVerification(t *testing.T) {
	const binding = `"binding":{"profileId":"p","connectorGeneration":"1"}`
	state := func(name, receipt string) string {
		sum := sha256.Sum256(document.Compact(decoded(t, receipt)))
		return `{` + binding + `,"` + name + `":` + receipt + `,"receiptSha256":"` + hex.EncodeToString(sum[:]) + `"}`
	}
	receipt := func(challenge, workspace string) string {
		return `{` + binding + `,"execution":{"ownerId":"o","taskId":"t"},"challengeSha256":"` + challenge + `","workspaceId":"` + workspace + `","entryCount":1}`
	}
	at := func(body, data string) Verdict { return Verification(call(t, "", body), ok(t, data), "s", "A", every) }
	const check, empty, look = `{"challenge":"c","workspaceId":"w"}`, `{"challenge":"c"}`, `{}`
	const crossed = "unknown " + crossedVerification
	verdicts(t, cases{
		"nothing yet":            {at(look, `{`+binding+`}`), "ok"},
		"verified":               {at(check, state("receipt", receipt("s", "w"))), "ok"},
		"seen":                   {at(look, state("receipt", receipt("s", "w"))), "ok"},
		"catalogue":              {at(empty, state("catalogueReceipt", receipt("s", ""))), "ok"},
		"the other kind":         {at(empty, state("receipt", receipt("s", "w"))), crossed},
		"another workspace":      {at(check, state("receipt", receipt("s", "v"))), crossed},
		"another challenge":      {at(check, state("receipt", receipt("r", "w"))), crossed},
		"another digest":         {at(check, `{`+binding+`,"receipt":`+receipt("s", "w")+`,"receiptSha256":"x"}`), crossed},
		"a digest of nothing":    {at(look, `{`+binding+`,"receiptSha256":"x"}`), crossed},
		"another connection":     {at(look, `{"binding":{"profileId":"p","connectorGeneration":"2"}}`), crossed},
		"another check":          {at(`{"checkId":"a"}`, `{`+binding+`,"checkId":"b"}`), "unknown crossed_connector_status_check"},
		"a check nobody named":   {at(look, `{`+binding+`,"checkId":"b"}`), "ok"},
		"unavailable, no reason": {Verification(Call{}, Reply{Status: "unavailable"}, "s", "A", every), "unavailable connector_verification_unavailable"},
		"no data":                {Verification(Call{}, Reply{Status: "ok"}, "s", "A", every), "unknown " + invalidVerification},
	})
}
