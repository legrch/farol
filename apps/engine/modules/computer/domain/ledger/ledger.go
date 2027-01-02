// Package ledger holds the rules of the Computer operation ledger: the
// original mutation and process attempts of one backend lifetime. It
// knows record phases, the ceiling on those in memory and which may leave it,
// which admissions a ledger refuses and how settled it is for a connector
// recovery. It holds no records and takes no lock; the ledger capability owns
// both.
package ledger

import "github.com/legrch/farol/apps/engine/modules/computer/domain/identity"

// Capacity is the most records one ledger keeps in memory. A record that Rests
// leaves it when a new one needs the place, so only records the journal cannot
// answer for fill it.
const Capacity = 4096

// Full reports that a ledger holding size records admits no other.
func Full(size int) bool {
	return size >= Capacity
}

// Phase is where one recorded attempt stands.
type Phase uint8

const (
	// Pending is an admitted attempt with no outcome yet.
	Pending Phase = iota
	// Settled is an attempt with a known, retained outcome.
	Settled
	// Unsettled is a finished attempt whose outcome is not known to be
	// settled. It never becomes retryable; only an observed durable result
	// settles it.
	Unsettled
)

// PhaseOf reads the phase of a record kept as a pending and a settled flag.
// A pending record is Pending whatever its settled flag says.
func PhaseOf(pending, settled bool) Phase {
	switch {
	case pending:
		return Pending
	case settled:
		return Settled
	default:
		return Unsettled
	}
}

// Outcome ends one pending attempt: the error its caller saw, if any, and
// whether its outcome is settled.
type Outcome struct {
	Failure error
	Settled bool
}

// Phase is the phase an attempt ends in.
func (o Outcome) Phase() Phase {
	if o.Settled {
		return Settled
	}
	return Unsettled
}

// State is the ledger's own admission state.
type State struct {
	// Frozen refuses every new admission for retirement; it never thaws.
	Frozen bool
	// Draining refuses new processes while retirement drains them.
	Draining bool
	// Each client closes its process admission when collection begins.
	DrainingChatGPT     bool
	DrainingClaudeLocal bool
	// The latest withdrawal stays on the shared ledger until admission reopens.
	chatGPTWithdrawal     *Withdrawal
	claudeLocalWithdrawal *Withdrawal
	// Reserved names the recovery owner, or is empty when there is none.
	Reserved identity.Client
	// Retired is the retirement refusal once one was decided.
	Retired error
}

// DrainingFor includes global retirement. An unknown admission cannot be
// excluded from either client's drain.
func (s State) DrainingFor(client identity.Client) bool {
	switch client {
	case identity.ChatGPT:
		return s.Draining || s.DrainingChatGPT
	case identity.ClaudeLocal:
		return s.Draining || s.DrainingClaudeLocal
	default:
		return s.Draining || s.DrainingChatGPT || s.DrainingClaudeLocal
	}
}

// Withdrawal publishes one verdict to all callers waiting for Done. The
// ledger gate protects the verdict until the channel closes.
type Withdrawal struct {
	Done      chan struct{}
	Confirmed bool
}

// BeginWithdrawal joins an active withdrawal or assigns a new one to the
// caller. The caller closes admission under the same ledger gate.
func (s *State) BeginWithdrawal(client identity.Client) (*Withdrawal, bool) {
	var current *Withdrawal
	switch client {
	case identity.ChatGPT:
		current = s.chatGPTWithdrawal
	case identity.ClaudeLocal:
		current = s.claudeLocalWithdrawal
	default:
		return nil, false
	}
	if current != nil {
		select {
		case <-current.Done:
		default:
			return current, false
		}
	}
	next := &Withdrawal{Done: make(chan struct{})}
	if client == identity.ChatGPT {
		s.chatGPTWithdrawal = next
	} else {
		s.claudeLocalWithdrawal = next
	}
	return next, true
}

// Reopen admits a settled client only after its withdrawal has succeeded.
// Retirement always wins, including a full drain that found no children.
func (s *State) Reopen(client identity.Client) bool {
	if s.Frozen || s.Draining || s.Retired != nil || !client.Valid() {
		return false
	}
	if !s.DrainingFor(client) {
		return true
	}
	switch client {
	case identity.ChatGPT:
		if s.chatGPTWithdrawal == nil || !s.chatGPTWithdrawal.Confirmed {
			return false
		}
		s.DrainingChatGPT = false
		s.chatGPTWithdrawal = nil
	case identity.ClaudeLocal:
		if s.claudeLocalWithdrawal == nil || !s.claudeLocalWithdrawal.Confirmed {
			return false
		}
		s.DrainingClaudeLocal = false
		s.claudeLocalWithdrawal = nil
	}
	return true
}

func (s State) blocks(client identity.Client) bool {
	return s.Reserved != "" && (s.Reserved == client || !client.Valid())
}

// Process is the state of a record's original process as the ledger's
// rules read it.
type Process struct {
	// ParticipantID and Full are fixed at admission, before preparation starts.
	ParticipantID string
	Full          bool
	// Unknown: its input, cancel or collection is uncertain, its publication was
	// attempted without an acknowledgement, or it has no collector.
	Unknown bool
	// Busy: input, cancellation, capture or collection is in progress.
	Busy bool
	// Result: its terminal result was captured. Service: its engine was
	// constructed. Published: its terminal publication was acknowledged.
	Result    bool
	Service   bool
	Published bool
	// Released: its published output left memory for the store.
	Released bool
}

// Edit is the identity of a Settings edit record: the workspace, path and
// Computer generation it was admitted for.
type Edit struct {
	Workspace  string
	Path       string
	Generation uint64
}

// Entry is one record as the ledger's rules read it.
type Entry struct {
	// Client is the original admission, including a refusal that outlives its attempt.
	Client identity.Client
	// Missing is a key without a record.
	Missing bool
	Phase   Phase
	// Process is the original process of a process record, nil otherwise.
	Process *Process
	// Earlier: the journal held the operation before the record's attempt,
	// which therefore owns nothing of it.
	Earlier bool
	// Rested: the record left memory. It keeps no attempt, and at most the
	// refusal that ran nothing; the journal answers for the rest, as for an
	// Earlier one.
	Rested bool
	// Edit is the identity of a Settings edit record, nil for every
	// connector-scoped record.
	Edit *Edit
}

// Only a known connector admission can belong exclusively to another client.
func (e Entry) foreign(client identity.Client) bool {
	return !e.Missing && e.Edit == nil && e.Client.Valid() && e.Client != client
}

// Entries yields entries until yield returns false.
type Entries func(yield func(Entry) bool)

// Rests reports that a record may leave memory: it is settled and the journal
// answers every later question about it. An edit stays, as does a process that is busy, uncertain, or still holds a result the
// journal has not acknowledged or its output in memory.
func Rests(e Entry) bool {
	if e.Missing || e.Phase != Settled || e.Edit != nil {
		return false
	}
	p := e.Process
	switch {
	case p == nil:
		return true
	case p.Unknown || p.Busy:
		return false
	case !p.Result && !p.Service:
		return true
	default:
		return p.Published && p.Released
	}
}
