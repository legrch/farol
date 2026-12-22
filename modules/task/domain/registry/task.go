package registry

import (
	"encoding/hex"
	"net/netip"
	"strings"
)

const (
	identifierLimit = 120
	labelLimit      = 80
	capabilityLimit = 120
	codeLimit       = 160
	addressLimit    = 2048
)

// Lifecycle is what a live task is doing. The values are the stored words.
type Lifecycle string

const (
	Idle      Lifecycle = "idle"
	Running   Lifecycle = "running"
	Cancelled Lifecycle = "cancelled"
	Completed Lifecycle = "completed"
	Failed    Lifecycle = "failed"
	Unknown   Lifecycle = "outcome_unknown"
)

func (l Lifecycle) valid() bool {
	return l == Idle || l == Running || l == Cancelled || l == Completed || l == Failed || l == Unknown
}

// Task is the durable part of a live task. An empty model, mode or URL means
// none; a codec must refuse a file that holds an empty string there.
type Task struct {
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

func (a AgentSummary) valid() bool {
	if a.Presence != Reported {
		return a.Presence <= Cleared && a == AgentSummary{Presence: a.Presence}
	}
	return (a.Binding == "" || digest(a.Binding)) &&
		(a.Phase == AgentRunning || a.Phase == AgentCompleted || a.Phase == AgentCancelled ||
			a.Phase == AgentFailed || a.Phase == AgentUnknown) &&
		bounded(a.WorkspaceID, identifierLimit) &&
		(a.Delivery == DeliveryNone || a.Delivery == DeliveryPending || a.Delivery == DeliveryAcknowledged) &&
		(a.Enforcement == EnforcementNone || a.Enforcement == EnforcementVerified) &&
		(a.Observation == "" || a.Observation == ObservationCurrent || a.Observation == ObservationUnavailable)
}

func digest(s string) bool {
	return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == ""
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

// normalized returns the task as the file would hold it, or a refusal.
// Identities are opaque and kept as they are; labels are trimmed.
func (t Task) normalized() (Task, error) {
	if !bounded(t.ID, identifierLimit) || !bounded(t.SessionID, identifierLimit) ||
		!bounded(t.TurnID, identifierLimit) || !t.Lifecycle.valid() ||
		!t.Agent.valid() || !t.Context.valid() {
		return Task{}, ErrValue
	}
	label := trim(t.Label)
	if !bounded(label, labelLimit) {
		return Task{}, ErrValue
	}
	t.Label = label
	for _, value := range []*string{&t.RequestedModel, &t.ObservedModel, &t.RequestedMode, &t.ObservedMode} {
		if *value == "" {
			continue
		}
		*value = trim(*value)
		if !bounded(*value, capabilityLimit) {
			return Task{}, ErrValue
		}
	}
	url, ok := address(t.ConversationURL)
	if !ok {
		return Task{}, ErrValue
	}
	t.ConversationURL = url
	return t, nil
}

// address returns the stored form of a conversation URL, empty for none. It
// refuses only what the file's reader, a browser's URL parser, surely refuses:
// text without a scheme, and a web address whose host or port cannot be parsed.
// It stays looser about the rest: what IDNA refuses in a non-ASCII or "xn--"
// host, a host ending in a number that is no IPv4 address, and everything
// about other schemes, "file" included. The wire adapter validates new
// addresses with the browser parser, so a file never gets such a value from us.
func address(value string) (string, bool) {
	if value == "" {
		return "", true
	}
	kept := strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(trim(value))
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
func endpoint(value string) bool {
	if literal, bracketed := strings.CutPrefix(value, "["); bracketed {
		inside, after, closed := strings.Cut(literal, "]")
		ip, err := netip.ParseAddr(inside)
		if !closed || err != nil || !ip.Is6() || ip.Zone() != "" {
			return false
		}
		number, found := strings.CutPrefix(after, ":")
		return (after == "" || found) && port(number)
	}
	name, number, _ := strings.Cut(value, ":")
	return host(name) && port(number)
}

// port is empty, or digits for at most 65535.
func port(value string) bool {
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

// host reports a name with none of the characters the URL standard forbids in a
// domain, which it looks for after percent-decoding.
func host(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		b := value[i]
		if b == '%' && i+2 < len(value) {
			if decoded, err := hex.DecodeString(value[i+1 : i+3]); err == nil {
				b = decoded[0]
				i += 2
			}
		}
		if b <= ' ' || b == 0x7F || strings.IndexByte(`#%/:<>?@[\]^|`, b) >= 0 {
			return false
		}
	}
	return true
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
