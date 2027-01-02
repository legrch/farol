package response

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

const (
	invalidVerification = "invalid_connector_verification"
	crossedVerification = "crossed_connector_verification"
)

// Connection judges what the engine says of this connection.
func Connection(call Call, reply Reply, answers string, valid Shapes) Verdict {
	if reply.Status != "ok" {
		if reply.Code == "" {
			reply.Code = "connector_verification_unavailable"
		}
		return Verdict{
			Status: reply.Status,
			Code:   reply.Code,
		}
	}
	data, _ := reply.Data.(*document.Object)
	if reply.Code != "" || !reply.Held || data == nil || !valid(answers, data) {
		return unknown(invalidVerification)
	}
	if !within(call.Binding, data.At("binding")) {
		return unknown(crossedVerification)
	}
	return Verdict{
		Status: "ok",
		Data:   data,
	}
}
