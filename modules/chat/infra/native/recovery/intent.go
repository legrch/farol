package recovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"reflect"

	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/pkg/ipc"
)

// PendingMatches reports whether raw is the exact pending intent of the
// prepared selection: its pinned digest, canonical field spellings, a strict
// single value, and the canonical encoding of the selected original input.
func PendingMatches(raw []byte, in store.PreparedEmptyInput) bool {
	if len(raw) < 2 || len(raw) > 65536 || sha256.Sum256(raw) != in.PendingSHA || ipc.ValidateJSON(raw) != nil || !ipc.CanonicalFields(raw, reflect.TypeFor[store.EmptyRecoveryInput]()) {
		return false
	}
	var original store.EmptyRecoveryInput
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&original) != nil || d.Decode(new(any)) != io.EOF {
		return false
	}
	canonical, err := json.Marshal(original)
	expected, expectedErr := json.Marshal(in.Original)
	return err == nil && expectedErr == nil && bytes.Equal(raw, canonical) && bytes.Equal(raw, expected)
}
