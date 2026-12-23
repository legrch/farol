package conversation

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

// RecordKind says what the one saved conversation of a profile is: an address
// the owner continues, or the mark that a sent conversation has none. The file
// names it "state"; it is no outcome of an operation.
type RecordKind string

const (
	RecordRetained   RecordKind = "retained"
	RecordUnresolved RecordKind = "unresolved"
)

// AddressUnavailable is the reason an unresolved record states.
const AddressUnavailable = "CHATGPT_CONVERSATION_URL_UNAVAILABLE"

const (
	// The longest address a record holds, in UTF-16 units.
	maxAddress = 2048
	stamp      = "2006-01-02T15:04:05.000Z"
)

var (
	operationShape = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	schemeShape    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.\-]*:`)
	webShape       = regexp.MustCompile(`^(?i:https?):`)
	// A web address also needs something that can name a host.
	hostShape = regexp.MustCompile(`^(?i:https?):[/\\]*[^/\\?#]`)
)

// Record is the saved conversation. It holds no prompt, answer or credential.
// Address is empty exactly when the record is unresolved.
type Record struct {
	State       RecordKind
	OperationID string
	Address     string
	UpdatedAt   string
}

// NewRecord builds the record of one finished operation. A nil address is one
// the page did not give, and marks the conversation unresolved. It refuses an
// operation or an address that no record may hold.
func NewRecord(operationID string, address *string, at time.Time) (Record, bool) {
	record := Record{State: RecordUnresolved, OperationID: operationID, UpdatedAt: at.UTC().Format(stamp)}
	if address != nil {
		kept, ok := Address(*address)
		if !ok {
			return Record{}, false
		}
		record.State, record.Address = RecordRetained, kept
	}
	if !record.Valid() {
		return Record{}, false
	}
	return record, true
}

// Valid reports whether the record is one that the file may hold as it stands.
func (r Record) Valid() bool {
	if !operationShape.MatchString(r.OperationID) {
		return false
	}
	if at, err := time.ParseInLocation(stamp, r.UpdatedAt, time.UTC); err != nil || at.Format(stamp) != r.UpdatedAt {
		return false
	}
	switch r.State {
	case RecordRetained:
		kept, ok := Address(r.Address)
		return ok && kept == r.Address
	case RecordUnresolved:
		return r.Address == ""
	}
	return false
}

// Address is the address a record keeps for the given text: without the blanks
// around it and without tabs and line breaks, as the TypeScript store writes
// it. It asks for a scheme and does not reproduce a browser's URL parser; which
// address is ever opened is decided by Canonical.
func Address(text string) (string, bool) {
	kept := strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, strings.TrimFunc(text, blank))
	if !schemeShape.MatchString(kept) || webShape.MatchString(kept) && !hostShape.MatchString(kept) ||
		len(utf16.Encode([]rune(kept))) > maxAddress {
		return "", false
	}
	return kept, true
}

// The blanks that TypeScript trims: Go counts U+0085 among them and not U+FEFF.
func blank(r rune) bool { return r == '\ufeff' || r != '\u0085' && unicode.IsSpace(r) }
