package document

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	completionKind     = "context_completion"
	CompletionCode     = "CONTEXT_COMPLETION"
	CompletionMismatch = Code("CONTEXT_COMPLETION_BINDING_MISMATCH")
	CompletionCorrupt  = Code("CONTEXT_COMPLETION_CORRUPT")
)

// Completion proves that an admitted operation reached the next epoch.
type Completion struct {
	Admission        session.Admission
	CheckpointID     string
	CheckpointSHA256 string
}

func EncodeCompletion(completion Completion) ([]byte, error) {
	return line(CompletionCode, completionKind,
		codec.Member{
			Name:  "admission",
			Value: admissionValue(completion.Admission),
		},
		codec.Member{
			Name:  "checkpointId",
			Value: completion.CheckpointID,
		},
		codec.Member{
			Name:  "checkpointSHA256",
			Value: completion.CheckpointSHA256,
		})
}

// DecodeCompletion does not compare the admission with the admission records;
// the store that reads them does.
func DecodeCompletion(value any, binding session.Binding, operationID string) (Completion, error) {
	f, ok := wrapped(value, completionKind, "admission", "checkpointId", "checkpointSHA256")
	var c Completion
	var valid [2]bool
	if ok {
		c.Admission, valid[0] = readAdmission(f["admission"])
		c.CheckpointID, valid[1] = session.Text(f["checkpointId"], identityLimit)
		c.CheckpointSHA256, _ = f["checkpointSHA256"].(string)
		ok = valid == [2]bool{true, true} && digest.Valid(c.CheckpointSHA256)
	}
	if !ok {
		return Completion{}, fault(value, CompletionCode)
	}
	if c.Admission.Binding != binding || c.Admission.Request.OperationID != operationID {
		return Completion{}, CompletionMismatch
	}
	return c, nil
}

// CompletedOperation is the operation a completion record names, before the
// binding it must belong to is judged.
func CompletedOperation(value any) (string, error) {
	f, ok := wrapped(value, completionKind, "admission", "checkpointId", "checkpointSHA256")
	if ok {
		var admission session.Admission
		if admission, ok = readAdmission(f["admission"]); ok {
			return admission.Request.OperationID, nil
		}
	}
	return "", CompletionCorrupt
}
