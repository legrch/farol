package recovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"reflect"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/ipc"
)

// intentRecord is the selection as the pending intent stores it. It has the
// application input's fields in its order, so the conversion between them stops
// compiling when the two differ.
type intentRecord struct {
	Profile             recovery.RecoveryProfile
	Selection           store.EmptyRecoverySelection
	OwnerID, ComputerID string
	AccessDigest        [32]byte
	Mutations           []recovery.ComputerSettledRecord
	Interrupted         *store.InterruptedRecovery         `json:",omitempty"`
	UnacknowledgedDev   bool                               `json:",omitempty"`
	InstalledEmpty      bool                               `json:",omitempty"`
	InstalledPreserved  bool                               `json:",omitempty"`
	Preserved           []recovery.ComputerPreservedRecord `json:",omitempty"`
	// Trusted owner maintenance only; the host verifies its pinned before-boot plan.
	ColdRestartBeforeBootSession string `json:",omitempty"`
}

// EncodeIntent writes the canonical bytes of one empty recovery selection, as
// the pending intent stores them and its prepared inspection pins them.
func EncodeIntent(in store.EmptyRecoveryInput) ([]byte, error) {
	return json.Marshal(intentRecord(in))
}

// PendingMatches reports whether raw is the exact pending intent of the
// prepared selection: its pinned digest, canonical field spellings, a strict
// single value, and the canonical encoding of the selected original input.
func PendingMatches(raw []byte, in store.PreparedEmptyInput) bool {
	if len(raw) < 2 || len(raw) > 65536 || sha256.Sum256(raw) != in.PendingSHA || ipc.ValidateJSON(raw) != nil || !ipc.CanonicalFields(raw, reflect.TypeFor[intentRecord]()) {
		return false
	}
	var original intentRecord
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&original) != nil || d.Decode(new(any)) != io.EOF {
		return false
	}
	canonical, err := json.Marshal(original)
	expected, expectedErr := EncodeIntent(in.Original)
	return err == nil && expectedErr == nil && bytes.Equal(raw, canonical) && bytes.Equal(raw, expected)
}
