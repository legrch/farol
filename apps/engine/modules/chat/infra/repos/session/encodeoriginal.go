package session

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	sourceKind     = "context_source"
	sourceCode     = "CONTEXT_SOURCE"
	sourceMismatch = Code("CONTEXT_SOURCE_BINDING_MISMATCH")
)

const historyLimit = 4096

func originalValue(o session.Original) codec.Object {
	return codec.Object{
		{Name: "schemaVersion", Value: 1.0}, {Name: "operationId", Value: o.OperationID},
		{Name: "binding", Value: o.Binding.Value()}, {Name: "source", Value: string(o.Source)},
		{Name: "sourceBoundary", Value: o.SourceBoundary}, {Name: "variant", Value: string(o.Variant)},
		{Name: "history", Value: o.History},
	}
}

func readOriginal(value any) (session.Original, bool) {
	f, ok := session.Fields(value, "schemaVersion", "operationId", "binding", "source", "sourceBoundary", "variant", "history")
	if !ok || f["schemaVersion"] != 1.0 {
		return session.Original{}, false
	}
	var o session.Original
	var valid [6]bool
	o.OperationID, valid[0] = session.Text(f["operationId"], identityLimit)
	o.Binding, valid[1] = session.ReadBinding(f["binding"])
	source, _ := f["source"].(string)
	o.Source = session.Source(source)
	valid[2] = o.Source.Valid()
	o.SourceBoundary, valid[3] = session.Text(f["sourceBoundary"], identityLimit)
	variant, _ := f["variant"].(string)
	o.Variant = session.Variant(variant)
	valid[4] = o.Variant == session.ReplacementHistory || o.Variant == session.CompactionItem
	o.History, valid[5] = f["history"].([]any)
	// Before any digest or comparison is taken over it.
	if valid[5] = valid[5] && session.Representable(o.History); valid[5] {
		o.History = session.Copy(o.History).([]any)
	}
	return o, valid == [6]bool{true, true, true, true, true, true} && len(o.History) <= historyLimit
}

func EncodeOriginal(original session.Original) ([]byte, error) {
	read, ok := readOriginal(originalValue(original))
	if !ok {
		return nil, Code(sourceCode + "_INVALID")
	}
	return body(sourceCode, sourceKind, "source", originalValue(read))
}

func DecodeOriginal(value any, binding session.Binding) (session.Original, error) {
	f, ok := wrapped(value, sourceKind, "source")
	var o session.Original
	if ok {
		o, ok = readOriginal(f["source"])
	}
	if !ok {
		return session.Original{}, fault(value, sourceCode)
	}
	if o.Binding != binding {
		return session.Original{}, sourceMismatch
	}
	return o, nil
}

// SourceDigest is what a publication expects of the original history it was
// made from.
func SourceDigest(original session.Original) string { return Digest(originalValue(original)) }
