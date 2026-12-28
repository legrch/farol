package connector

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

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
func ValidID(value string) bool { return wireID.MatchString(value) }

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
		ValidDigest(p.ApprovalDigest) && ValidID(p.PublishOperationID)
}
