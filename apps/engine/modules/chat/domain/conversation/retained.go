package conversation

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/host"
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
	schemeShape = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.\-]*:`)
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
	return newRecord(operationID, address, at.UTC().Format(stamp))
}

// ReadRecord checks the stored state and reason against the address. Only an
// unresolved conversation has a reason, and only a retained one has an address.
func ReadRecord(state RecordKind, operationID, updatedAt string, address, reason *string) (Record, bool) {
	if address == nil {
		if reason == nil || *reason != AddressUnavailable {
			return Record{}, false
		}
	} else if reason != nil {
		return Record{}, false
	}
	record, ok := newRecord(operationID, address, updatedAt)
	if !ok || record.State != state {
		return Record{}, false
	}
	return record, true
}

func newRecord(operationID string, address *string, updatedAt string) (Record, bool) {
	if !uuid.V4(operationID) {
		return Record{}, false
	}
	if at, err := time.ParseInLocation(stamp, updatedAt, time.UTC); err != nil || at.Format(stamp) != updatedAt {
		return Record{}, false
	}
	record := Record{State: RecordUnresolved, OperationID: operationID, UpdatedAt: updatedAt}
	if address != nil {
		kept, ok := Address(*address)
		if !ok {
			return Record{}, false
		}
		record.State, record.Address = RecordRetained, kept
	}
	return record, true
}

// Valid also requires an address already in its stored form.
func (r Record) Valid() bool {
	var address *string
	if r.State == RecordRetained {
		address = &r.Address
	}
	record, ok := newRecord(r.OperationID, address, r.UpdatedAt)
	return ok && record == r
}

// Address is the address a record keeps for the given text: without the blanks
// around it and without tabs and line breaks, as the TypeScript store writes
// it. It asks for a scheme, and for a host and port that TypeScript's schema
// would accept on load; which address is ever opened is decided by Canonical.
func Address(text string) (string, bool) {
	kept := strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, strings.TrimFunc(text, blank))
	if !schemeShape.MatchString(kept) || !host.Parses(kept) ||
		len(utf16.Encode([]rune(kept))) > maxAddress {
		return "", false
	}
	return kept, true
}

// The blanks that TypeScript trims: Go counts U+0085 among them and not U+FEFF.
func blank(r rune) bool {
	return r == '\ufeff' || r != '\u0085' && unicode.IsSpace(r)
}
