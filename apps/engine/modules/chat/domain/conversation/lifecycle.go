package conversation

import (
	"encoding/hex"
	"net/netip"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

const (
	identifierLimit = 120
	labelLimit      = 80
	capabilityLimit = 120
	codeLimit       = 160
	addressLimit    = 2048
)

// Lifecycle is what a live tab is doing. The values are the stored words.
type Lifecycle string

const (
	Idle         Lifecycle = "idle"
	Running      Lifecycle = "running"
	Cancelled    Lifecycle = "cancelled"
	TabCompleted Lifecycle = "completed"
	Failed       Lifecycle = "failed"
	Unknown      Lifecycle = "outcome_unknown"
)

func (l Lifecycle) valid() bool {
	return l == Idle || l == Running || l == Cancelled || l == TabCompleted || l == Failed || l == Unknown
}

// Tab is the durable part of a live tab. An empty model, mode or URL means
// none; a codec must refuse a file that holds an empty string there.
type Tab struct {
	ID, SessionID, TurnID         string
	Label                         string
	RequestedModel, ObservedModel string
	RequestedMode, ObservedMode   string
	HasComputer, Pinned           bool
	Lifecycle                     Lifecycle
	Agent                         AgentSummary
	Context                       ContextSummary
	ConversationURL               string
}

// Presence keeps the difference the file keeps between a summary that was never
// written and one that was cleared to null.
type Presence uint8

const (
	Omitted Presence = iota
	Cleared
	Reported
)

type AgentPhase string

const (
	AgentRunning   AgentPhase = "running"
	AgentCompleted AgentPhase = "completed"
	AgentCancelled AgentPhase = "cancelled"
	AgentFailed    AgentPhase = "failed"
	AgentUnknown   AgentPhase = "outcome_unknown"
)

type Delivery string

const (
	DeliveryNone         Delivery = "not_applicable"
	DeliveryPending      Delivery = "pending"
	DeliveryAcknowledged Delivery = "acknowledged"
)

type Enforcement string

const (
	EnforcementNone     Enforcement = "not_applicable"
	EnforcementVerified Enforcement = "verified"
)

// Observation is empty for an Agent whose summary does not say.
type Observation string

const (
	ObservationCurrent     Observation = "current"
	ObservationUnavailable Observation = "unavailable"
)

// AgentSummary is what a task shows of its Agent. It has no field for the
// Agent's content.
type AgentSummary struct {
	Presence        Presence
	Binding         string
	Phase           AgentPhase
	WorkspaceID     string
	Delivery        Delivery
	Enforcement     Enforcement
	ResultAvailable bool
	Observation     Observation
}

// pending reports an Agent that still owes a result: it runs, or its parent has
// not acknowledged what it completed.
func (a AgentSummary) pending() bool {
	return a.Presence == Reported &&
		(a.Phase == AgentRunning || (a.Phase == AgentCompleted && a.Delivery != DeliveryAcknowledged))
}

// abandoned is what is left of an Agent that owes a result. No version runs one
// and nothing can take its result, so what became of it is not known. What says
// which assignment it was and where it ran is kept.
func (a AgentSummary) abandoned() AgentSummary {
	return AgentSummary{
		Presence: Reported, Binding: a.Binding, Phase: AgentUnknown, WorkspaceID: a.WorkspaceID,
		Delivery: DeliveryNone, Enforcement: EnforcementNone,
	}
}

func (a AgentSummary) valid() bool {
	if a.Presence != Reported {
		return a.Presence <= Cleared && a == AgentSummary{Presence: a.Presence}
	}
	return (a.Binding == "" || digest.Valid(a.Binding)) &&
		(a.Phase == AgentRunning || a.Phase == AgentCompleted || a.Phase == AgentCancelled ||
			a.Phase == AgentFailed || a.Phase == AgentUnknown) &&
		bounded(a.WorkspaceID, identifierLimit) &&
		(a.Delivery == DeliveryNone || a.Delivery == DeliveryPending || a.Delivery == DeliveryAcknowledged) &&
		(a.Enforcement == EnforcementNone || a.Enforcement == EnforcementVerified) &&
		(a.Observation == "" || a.Observation == ObservationCurrent || a.Observation == ObservationUnavailable)
}

// ContextStage is where a task's context continuity stands, as the file's
// "phase" word. It is state, not the outcome of an operation.
type ContextStage string

const (
	ContextActive      ContextStage = "active"
	ContextQuiescing   ContextStage = "quiescing"
	ContextRequested   ContextStage = "checkpoint_requested"
	ContextValidated   ContextStage = "validated"
	ContextStored      ContextStage = "durably_stored"
	ContextOffered     ContextStage = "handoff_offered"
	ContextConfirmed   ContextStage = "host_context_confirmed"
	ContextRetired     ContextStage = "old_epoch_retired"
	ContextBlocked     ContextStage = "blocked"
	ContextUnconfirmed ContextStage = "outcome_unknown"
)

func (p ContextStage) valid() bool {
	switch p {
	case ContextActive, ContextQuiescing, ContextRequested, ContextValidated, ContextStored,
		ContextOffered, ContextConfirmed, ContextRetired, ContextBlocked, ContextUnconfirmed:
		return true
	}
	return false
}

// Source is empty when the summary names none.
type Source string

const (
	SourceAgent   Source = "retained_agent"
	SourceHistory Source = "canonical_history"
)

// ContextSummary is what a task shows of its context continuity.
type ContextSummary struct {
	Presence Presence
	Epoch    uint64
	Phase    ContextStage
	Source   Source
	Code     string
}

func (c ContextSummary) valid() bool {
	if c.Presence != Reported {
		return c.Presence <= Cleared && c == ContextSummary{Presence: c.Presence}
	}
	return c.Epoch >= 1 && c.Epoch <= maxInteger && c.Phase.valid() &&
		(c.Source == "" || c.Source == SourceAgent || c.Source == SourceHistory) &&
		(c.Code == "" || bounded(c.Code, codeLimit))
}

// Portable reports that the task's identities and its conversation address can
// be carried as they are. The file allows half of a surrogate pair, which no
// frame of the desktop protocol does, and a replacement in its place could make
// two identities meet.
func (t Tab) Portable() bool {
	return utf8.ValidString(t.ID) && utf8.ValidString(t.SessionID) && utf8.ValidString(t.TurnID) &&
		utf8.ValidString(t.Agent.WorkspaceID) && utf8.ValidString(t.ConversationURL)
}

// normalized returns the task as the file would hold it, or a refusal.
// Identities are opaque and kept as they are; labels are trimmed.
func (t Tab) normalized() (Tab, error) {
	if !bounded(t.ID, identifierLimit) || !bounded(t.SessionID, identifierLimit) ||
		!bounded(t.TurnID, identifierLimit) || !t.Lifecycle.valid() ||
		!t.Agent.valid() || !t.Context.valid() {
		return Tab{}, ErrValue
	}
	label := trim(t.Label)
	if !bounded(label, labelLimit) {
		return Tab{}, ErrValue
	}
	t.Label = label
	for _, value := range []*string{&t.RequestedModel, &t.ObservedModel, &t.RequestedMode, &t.ObservedMode} {
		if *value == "" {
			continue
		}
		*value = trim(*value)
		if !bounded(*value, capabilityLimit) {
			return Tab{}, ErrValue
		}
	}
	url, ok := tabAddress(t.ConversationURL)
	if !ok {
		return Tab{}, ErrValue
	}
	t.ConversationURL = url
	return t, nil
}

// tabAddress returns the stored form of a conversation URL, empty for none. It
// refuses only what the file's reader, a browser's URL parser, surely refuses:
// text without a scheme, and a web address whose host or port cannot be parsed.
// It stays looser about the rest: what IDNA refuses in a non-ASCII or "xn--"
// host, a non-ASCII host that ends in a number and is no IPv4 address, and
// everything about other schemes, "file" included. So it does not stand in for
// the browser parser: whoever brings a new address into the state must pass only
// one that the browser parser accepted, or the file may become unreadable.
func tabAddress(value string) (string, bool) {
	if value == "" {
		return "", true
	}
	text := trim(value)
	if _, ok := length(text); !ok {
		return "", false
	}
	kept := joined(strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(text))
	count, ok := length(kept)
	if !ok || count > addressLimit {
		return "", false
	}
	scheme, rest, found := strings.Cut(strings.TrimFunc(kept, func(r rune) bool { return r <= ' ' }), ":")
	if !found || !named(scheme) {
		return "", false
	}
	switch strings.ToLower(scheme) {
	case "http", "https", "ws", "wss", "ftp":
		authority := strings.TrimLeft(rest, `/\`)
		if end := strings.IndexAny(authority, `/\?#`); end >= 0 {
			authority = authority[:end]
		}
		if !endpoint(authority[strings.LastIndex(authority, "@")+1:]) {
			return "", false
		}
	}
	return kept, true
}

// endpoint reports whether the host and port of a web address parse.
// joined writes a high and a low surrogate half that taking a tab or a line end
// out has brought together as the one character a JavaScript string then holds.
func joined(value string) string {
	for i := 0; i+6 <= len(value); i++ {
		first, high := surrogate(value[i:])
		second, more := surrogate(value[i+3:])
		if first && high && second && !more {
			value = value[:i] + string(utf16.DecodeRune(half(value[i:]), half(value[i+3:]))) + value[i+6:]
		}
	}
	return value
}

// half is the code unit of a surrogate written in three bytes.
func half(value string) rune {
	return 0xD000 | rune(value[1]&0x3F)<<6 | rune(value[2]&0x3F)
}

func endpoint(value string) bool {
	if literal, bracketed := strings.CutPrefix(value, "["); bracketed {
		inside, after, closed := strings.Cut(literal, "]")
		ip, err := netip.ParseAddr(inside)
		if !closed || err != nil || !ip.Is6() || ip.Zone() != "" {
			return false
		}
		number, found := strings.CutPrefix(after, ":")
		return (after == "" || found) && validPort(number)
	}
	name, number, _ := strings.Cut(value, ":")
	return validHost(name) && validPort(number)
}

// validPort accepts a value that is empty, or digits for at most 65535.
func validPort(value string) bool {
	number := 0
	for _, digit := range []byte(value) {
		if digit < '0' || digit > '9' {
			return false
		}
		if number = number*10 + int(digit-'0'); number > 65535 {
			return false
		}
	}
	return true
}

// host reports a name the URL standard can take, judged after percent-decoding:
// characters it forbids in no domain, and an IPv4 address where the name ends in
// a number. U+FFFD, which also stands for a lone surrogate and for bytes that
// are not UTF-8, is refused by IDNA wherever it is.
func validHost(value string) bool {
	name := unescaped(value)
	if name == "" || !utf8.ValidString(name) || strings.ContainsRune(name, utf8.RuneError) {
		return false
	}
	ascii := true
	for i := range len(name) {
		b := name[i]
		if b <= ' ' || b == 0x7F || strings.IndexByte(`#%/:<>?@[\]^|`, b) >= 0 {
			return false
		}
		ascii = ascii && b < utf8.RuneSelf
	}
	// IDNA maps other names before their numbers are read, fullwidth digits and
	// dots included, which is not done here.
	return !ascii || numeric(name)
}

// unescaped decodes each %XX and keeps any other percent sign.
func unescaped(value string) string {
	var out []byte
	for i := 0; i < len(value); i++ {
		if value[i] == '%' && i+2 < len(value) {
			if decoded, err := hex.DecodeString(value[i+1 : i+3]); err == nil {
				out = append(out, decoded[0])
				i += 2
				continue
			}
		}
		out = append(out, value[i])
	}
	return string(out)
}

// numeric refuses a name that ends in a number and is no IPv4 address: one to
// four numbers, where the last one fills the bytes the others leave. One
// trailing dot counts for nothing.
func numeric(name string) bool {
	parts := strings.Split(strings.TrimSuffix(name, "."), ".")
	last := parts[len(parts)-1]
	if _, ok := part(last); !ok && (last == "" || strings.Trim(last, "0123456789") != "") {
		return true
	}
	if len(parts) > 4 {
		return false
	}
	for i, each := range parts {
		limit := uint64(0xFF)
		if i == len(parts)-1 {
			limit = 1<<(8*(5-len(parts))) - 1
		}
		if value, ok := part(each); !ok || value > limit {
			return false
		}
	}
	return true
}

// part reads one number of an IPv4 address: hexadecimal after 0x, octal after
// another leading zero, else decimal. A prefix alone is zero, and a number too
// large for any address stays too large.
func part(value string) (uint64, bool) {
	if value == "" {
		return 0, false
	}
	base, digits := 10, "0123456789"
	switch {
	case len(value) > 1 && (value[:2] == "0x" || value[:2] == "0X"):
		value, base, digits = value[2:], 16, "0123456789abcdefABCDEF"
	case len(value) > 1 && value[0] == '0':
		value, base, digits = value[1:], 8, "01234567"
	}
	if strings.Trim(value, digits) != "" {
		return 0, false
	}
	// Only digits of the base are left: nothing is zero, and a number out of
	// range comes back as the largest one, over every limit.
	number, _ := strconv.ParseUint(value, base, 64)
	return number, true
}

func named(scheme string) bool {
	for i, r := range scheme {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		if !letter && (i == 0 || !strings.ContainsRune("0123456789+-.", r)) {
			return false
		}
	}
	return scheme != ""
}
