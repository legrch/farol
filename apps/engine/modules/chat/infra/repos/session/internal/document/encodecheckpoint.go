package document

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	checkpointKind     = "context_checkpoint"
	CheckpointCode     = "CHECKPOINT_STATE"
	checkpointMismatch = Code("CHECKPOINT_BINDING_MISMATCH")
)

func EncodeCheckpoint(envelope session.Envelope, maximumContent int) ([]byte, error) {
	valid, err := session.ValidateEnvelope(envelope.Value(), maximumContent)
	if err != nil {
		return nil, err
	}
	return body(CheckpointCode, checkpointKind, "checkpoint", valid.Value())
}

func DecodeCheckpoint(value any, binding session.Binding, maximumContent int) (session.Envelope, error) {
	f, ok := wrapped(value, checkpointKind, "checkpoint")
	if !ok {
		return session.Envelope{}, fault(value, CheckpointCode)
	}
	envelope, err := session.ValidateEnvelope(f["checkpoint"], maximumContent)
	if err != nil {
		return session.Envelope{}, err
	}
	if envelope.Binding != binding {
		return session.Envelope{}, checkpointMismatch
	}
	return envelope, nil
}
