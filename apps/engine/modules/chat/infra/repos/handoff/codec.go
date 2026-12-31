package handoff

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func (s *holder) encode(r handoff.Record) ([]byte, error) {
	if r.Validate() != nil {
		return nil, fail(Invalid, false)
	}
	retirement, err := json.Marshal(r.Receipt.Write)
	if err != nil || len(retirement) > maxRetirementBytes {
		return nil, fail(Invalid, false)
	}
	raw, err := json.Marshal(r)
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
	var r handoff.Record
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF {
		return r, fail(Invalid, false)
	}
	canonical, err := s.encode(r)
	if err != nil || !bytes.Equal(raw, canonical) {
		return r, fail(Invalid, false)
	}
	return r, nil
}

func (r *Repository) Digest(value handoff.Record) ([32]byte, error) {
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
