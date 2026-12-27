package response

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const (
	invalidVerification = "invalid_connector_verification"
	crossedVerification = "crossed_connector_verification"
)

// Verification judges what the engine keeps of the check of this connection.
// challenge is the SHA-256 of the one challenge that counts.
func Verification(call Call, reply Reply, challenge, answers string, valid Shapes) Verdict {
	if reply.Status != "ok" {
		if reply.Code == "" {
			reply.Code = "connector_verification_unavailable"
		}
		return Verdict{Status: reply.Status, Code: reply.Code}
	}
	data, _ := reply.Data.(*document.Object)
	if reply.Code != "" || !reply.Held || data == nil || !valid(answers, data) {
		return unknown(invalidVerification)
	}
	receipt, catalogue := data.At("receipt"), data.At("catalogueReceipt")
	if !within(call.Binding, data.At("binding")) || receipt != nil && catalogue != nil ||
		(receipt == nil && catalogue == nil) == has(data, "receiptSha256") {
		return unknown(crossedVerification)
	}
	for _, held := range []*document.Object{receipt, catalogue} {
		if held == nil {
			continue
		}
		sum := sha256.Sum256(document.Compact(held))
		if !within(call.Binding, held.At("binding")) || !within(call.Execution, held.At("execution")) ||
			held.Text("challengeSha256") != challenge || number(held, "entryCount") > 500 || number(held, "workspaceCount") != 0 ||
			hex.EncodeToString(sum[:]) != data.Text("receiptSha256") {
			return unknown(crossedVerification)
		}
	}
	// A look may be answered with another check's ID only where it named none; a
	// check gives a receipt of the kind it asked for, about its workspace.
	switch {
	case !has(call.Body, "challenge"):
		if has(call.Body, "checkId") && has(data, "checkId") && data.Text("checkId") != call.Body.Text("checkId") {
			return unknown("crossed_connector_status_check")
		}
	case has(call.Body, "workspaceId"):
		if receipt == nil || receipt.Text("workspaceId") != call.Body.Text("workspaceId") {
			return unknown(crossedVerification)
		}
	case catalogue == nil:
		return unknown(crossedVerification)
	}
	return Verdict{Status: "ok", Data: data}
}
