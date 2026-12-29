package session

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	publicationKind    = "context_checkpoint_publication"
	publicationCode    = "CONTEXT_PUBLICATION"
	publicationBinding = Code("CONTEXT_PUBLICATION_BINDING_MISMATCH")
	publicationSource  = Code("CONTEXT_PUBLICATION_SOURCE_MISMATCH")
	publicationDigest  = Code("CONTEXT_PUBLICATION_DIGEST_MISMATCH")
	publicationInvalid = Code("CONTEXT_PUBLICATION_INVALID")
)

// Expected is what a publication was admitted under.
type Expected struct {
	Source       session.Original
	SourceSHA256 string
	SourceEpoch  int64
	Policy       Policy
}

// Publication is the whole intent to publish one checkpoint.
type Publication struct {
	Checkpoint session.Envelope
	Expected   Expected
}

// Value is the request in the key order its digest is taken over.
func (p Publication) Value() codec.Object {
	return codec.Object{
		{Name: "checkpoint", Value: p.Checkpoint.Value()},
		{Name: "expected", Value: codec.Object{
			{Name: "source", Value: originalValue(p.Expected.Source)},
			{Name: "sourceSHA256", Value: p.Expected.SourceSHA256},
			{Name: "sourceEpoch", Value: float64(p.Expected.SourceEpoch)},
			{Name: "policy", Value: p.Expected.Policy.value()},
		}},
	}
}

// publication is a request that satisfies its schema and whose checkpoint is
// not validated yet.
type publication struct {
	checkpoint any
	expected   Expected
}

func readPublication(value any) (publication, bool) {
	f, ok := session.Fields(value, "checkpoint", "expected")
	if !ok {
		return publication{}, false
	}
	e, ok := session.Fields(f["expected"], "source", "sourceSHA256", "sourceEpoch", "policy")
	if !ok {
		return publication{}, false
	}
	p := publication{checkpoint: f["checkpoint"]}
	var valid [3]bool
	p.expected.Source, valid[0] = readOriginal(e["source"])
	p.expected.SourceSHA256, _ = e["sourceSHA256"].(string)
	p.expected.SourceEpoch, valid[1] = session.Positive(e["sourceEpoch"])
	p.expected.Policy, valid[2] = readPolicy(e["policy"])
	return p, valid == [3]bool{true, true, true} && digest.Valid(p.expected.SourceSHA256)
}

// check validates the checkpoint and that it was made from the expected
// source.
func (p publication) check(maximumContent int) (Publication, error) {
	envelope, err := session.ValidateEnvelope(p.checkpoint, maximumContent)
	if err != nil {
		return Publication{}, err
	}
	source := p.expected.Source
	if envelope.Binding != source.Binding || envelope.OperationID != source.OperationID ||
		envelope.Source != source.Source || envelope.SourceBoundary != source.SourceBoundary ||
		envelope.Epoch != p.expected.SourceEpoch || Digest(originalValue(source)) != p.expected.SourceSHA256 {
		return Publication{}, publicationSource
	}
	return Publication{envelope, p.expected}, nil
}

// CheckPublication accepts a request a caller built.
func CheckPublication(value any, maximumContent int) (Publication, error) {
	p, ok := readPublication(value)
	if !ok {
		return Publication{}, publicationInvalid
	}
	return p.check(maximumContent)
}

// EncodePublication returns the record and the digest of its request.
func EncodePublication(request Publication, maximumContent int) ([]byte, string, error) {
	checked, err := CheckPublication(request.Value(), maximumContent)
	if err != nil {
		return nil, "", err
	}
	value := checked.Value()
	sum := Digest(value)
	data, err := line(publicationCode, publicationKind,
		codec.Member{Name: "request", Value: value},
		codec.Member{Name: "requestSHA256", Value: sum})
	if err != nil {
		return nil, "", err
	}
	return data, sum, nil
}

func DecodePublication(value any, binding session.Binding, maximumContent int) (Publication, string, error) {
	f, ok := wrapped(value, publicationKind, "request", "requestSHA256")
	var p publication
	var sum string
	if ok {
		p, ok = readPublication(f["request"])
		sum, _ = f["requestSHA256"].(string)
		ok = ok && digest.Valid(sum)
	}
	if !ok {
		return Publication{}, "", fault(value, publicationCode)
	}
	request, err := p.check(maximumContent)
	if err != nil {
		return Publication{}, "", err
	}
	if request.Checkpoint.Binding != binding {
		return Publication{}, "", publicationBinding
	}
	if Digest(request.Value()) != sum {
		return Publication{}, "", publicationDigest
	}
	return request, sum, nil
}
