package document

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	admissionKind = "context_admission"
	AdmissionCode = "CONTEXT_ADMISSION"
)

func admissionValue(a session.Admission) codec.Object {
	return codec.Object{
		{
			Name:  "binding",
			Value: a.Binding.Value(),
		}, {
			Name:  "sourceEpoch",
			Value: float64(a.SourceEpoch),
		},
		{
			Name:  "request",
			Value: a.Request.Value(),
		},
	}
}

func readAdmission(value any) (session.Admission, bool) {
	f, ok := session.Fields(value, "binding", "sourceEpoch", "request")
	if !ok {
		return session.Admission{}, false
	}
	var a session.Admission
	var valid [3]bool
	a.Binding, valid[0] = session.ReadBinding(f["binding"])
	a.SourceEpoch, valid[1] = session.Positive(f["sourceEpoch"])
	a.Request, valid[2] = session.ReadRequest(f["request"])
	return a, valid == [3]bool{true, true, true}
}

// EncodeAdmission checks nothing: TypeScript writes the admission it was asked
// for, and the session's own rules refuse an invalid request before it.
func EncodeAdmission(admission session.Admission) ([]byte, error) {
	return body(AdmissionCode, admissionKind, "admission", admissionValue(admission))
}

func DecodeAdmission(value any) (session.Admission, error) {
	f, ok := wrapped(value, admissionKind, "admission")
	var a session.Admission
	if ok {
		a, ok = readAdmission(f["admission"])
	}
	if !ok {
		return session.Admission{}, fault(value, AdmissionCode)
	}
	return a, nil
}
