// Package identity defines the connector identities and receipts admitted on the desktop wire.
package identity

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

// Binding names one connector generation of one runtime in one backend
// lifetime. Every field is an opaque identifier; decimal fields stay text.
type Binding struct {
	BuildID             string
	ProfileID           string
	BackendGeneration   string
	RuntimeID           string
	ConnectorGeneration string
}

// Execution is the durable participant identity one Open admits.
type Execution struct {
	OwnerID       string
	SessionID     string
	TaskID        string
	TaskEpoch     string
	ParticipantID string
	TurnID        string
	Generation    string
}

// Publication is the acknowledged authority publication one connector
// generation is bound to. Every field is compared exactly.
type Publication struct {
	Fence              string
	StoreRevision      string
	SettingsRevision   string
	Generation         string
	ApprovalDigest     string
	PublishOperationID string
}

// The limits of the values the desktop and the backend name to each other. The
// closed wire has the same ones: a value within them is spelled as the wire
// admits it.

var (
	wireID      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	wireDecimal = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})$`)
)

// textLimit is how many bytes a short text may have.
const textLimit = 256

// ValidID reports an identifier of the wire.
func ValidID(value string) bool {
	return wireID.MatchString(value)
}

// ValidDecimal reports the canonical decimal of a 64-bit number.
func ValidDecimal(value string) bool {
	if !wireDecimal.MatchString(value) {
		return false
	}
	_, err := strconv.ParseUint(value, 10, 64)
	return err == nil
}

// validText reports a short text of one line. A byte that is no text counts as
// the character that stands for it once the value is spelled.
func validText(value string) bool {
	length := 0
	for _, r := range value {
		length += utf8.RuneLen(r)
	}
	return length > 0 && length <= textLimit && !strings.ContainsAny(value, "\x00\r\n")
}

// Valid reports a binding within its limits.
func (b Binding) Valid() bool {
	return validText(b.BuildID) && ValidID(b.ProfileID) && ValidID(b.BackendGeneration) && ValidID(b.RuntimeID) &&
		ValidDecimal(b.ConnectorGeneration)
}

// Valid reports an execution within its limits.
func (e Execution) Valid() bool {
	return ValidID(e.OwnerID) && ValidID(e.SessionID) && ValidID(e.TaskID) && ValidDecimal(e.TaskEpoch) &&
		ValidID(e.ParticipantID) && ValidID(e.TurnID) && ValidDecimal(e.Generation)
}

// Valid reports a publication within its limits.
func (p Publication) Valid() bool {
	return ValidDecimal(p.Fence) && ValidDecimal(p.StoreRevision) && ValidDecimal(p.SettingsRevision) && ValidDecimal(p.Generation) &&
		digest.Valid(p.ApprovalDigest) && ValidID(p.PublishOperationID)
}
