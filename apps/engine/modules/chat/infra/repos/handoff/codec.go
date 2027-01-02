package handoff

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	retirementrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/retirement"
)

// The stored order is part of the digest acknowledged by the host.
type storedRecord struct {
	Version     int
	Stage       handoff.Stage
	Origin      handoff.Origin
	Publication handoff.Publication
	Receipt     storedReceipt
	ACK         *handoff.ACK
	Terminal    *handoff.Terminal
	Consumption *handoff.Consumption
}

type storedReceipt struct {
	Write             retirementrepo.Write
	PublicationDigest [32]byte
}

func stored(r handoff.Record) storedRecord {
	return storedRecord{
		Version:     r.Version,
		Stage:       r.Stage,
		Origin:      r.Origin,
		Publication: r.Publication,
		Receipt: storedReceipt{
			Write:             retirementrepo.Write(r.Receipt.Write),
			PublicationDigest: r.Receipt.PublicationDigest,
		},
		ACK:         r.ACK,
		Terminal:    r.Terminal,
		Consumption: r.Consumption,
	}
}

func (v storedRecord) record() handoff.Record {
	return handoff.Record{
		Version:     v.Version,
		Stage:       v.Stage,
		Origin:      v.Origin,
		Publication: v.Publication,
		Receipt: journal.RetirementReceipt{
			Write:             journal.RetirementWrite(v.Receipt.Write),
			PublicationDigest: v.Receipt.PublicationDigest,
		},
		ACK:         v.ACK,
		Terminal:    v.Terminal,
		Consumption: v.Consumption,
	}
}

func (s *holder) encode(r handoff.Record) ([]byte, error) {
	if r.Validate() != nil {
		return nil, fail(Invalid, false)
	}
	value := stored(r)
	write, err := json.Marshal(value.Receipt.Write)
	if err != nil || len(write) > maxRetirementBytes {
		return nil, fail(Invalid, false)
	}
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > maxBytes {
		return nil, fail(Invalid, false)
	}
	return raw, nil
}

func (s *holder) decode(raw []byte) (handoff.Record, error) {
	if len(raw) == 0 || len(raw) > maxBytes || !utf8.Valid(raw) || !boundedDepth(raw) {
		return handoff.Record{}, fail(Invalid, false)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var value storedRecord
	if dec.Decode(&value) != nil || dec.Decode(new(any)) != io.EOF {
		return value.record(), fail(Invalid, false)
	}
	r := value.record()
	canonical, err := s.encode(r)
	if err != nil || !bytes.Equal(raw, canonical) {
		return r, fail(Invalid, false)
	}
	return r, nil
}

func (r *Repo) DigestHandoff(value handoff.Record) ([32]byte, error) {
	if r == nil || r.owner == nil {
		return [32]byte{}, fail(Invalid, false)
	}
	raw, err := r.owner.encode(value)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}

func boundedDepth(raw []byte) bool {
	depth := 0
	quoted, escape := false, false
	for _, c := range raw {
		if quoted {
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if c == '"' {
			quoted = true
		} else if c == '{' || c == '[' {
			depth++
			if depth > 24 {
				return false
			}
		} else if c == '}' || c == ']' {
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return !quoted && depth == 0
}
