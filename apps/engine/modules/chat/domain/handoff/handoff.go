// Package handoff holds the clean retirement chain of Chat and the records that
// the recovery of an empty profile builds on.
package handoff

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// Binding is pinned by trusted boot/host before spawn. Roots identify
// physical directories, not paths selected by a transport request.
type Binding struct {
	ProfileID         string
	BackendGeneration string
	BuildID           string
	HostLifetimeID    string
	ChildLaunchID     string
	ParentRoot        journal.Root
	ChatRoot          journal.Root
}

// Publication identifies the actual origin receipt independently of the
// handoff ID and of the subsequent persistence head digest.
type Publication struct {
	Binding       Binding
	HandoffID     string
	ReceiptDigest [32]byte
}

type Stage string

const (
	Captured     Stage = "ORIGIN_CAPTURED"
	Acknowledged Stage = "HOST_ACKNOWLEDGED"
	Terminated   Stage = "CHILD_TERMINATED"
	Consumed     Stage = "SUCCESSOR_CONSUMED"
)

type Origin string

const LiveOwner Origin = "LIVE_OWNER_CALLBACK"

// ACK is a distinct explicit initiating-host acknowledgement. It is not
// a result ACK, transport write, receipt read or descriptor-close observation.
type ACK struct {
	Publication Publication
}

type StopMode string

const (
	GracefulStop StopMode = "GRACEFUL_STOP"
	ForcedStop   StopMode = "FORCED_STOP"
)

type TerminalKind string

const NormalExit TerminalKind = "NORMAL_EXIT"

// KnownACKDigest must be the head returned by durable Acknowledge, retained by
// the initiating host before observing its exact child. EOF/PID absence have no
// representation here. Only trusted host mechanics may supply this observation.
type Terminal struct {
	Publication    Publication
	KnownACKDigest [32]byte
	Kind           TerminalKind
	StopMode       StopMode
	ExitCode       *int
	Signal         string
}

// PreviousHostDrainConfirmed is supplied only by the trusted host's independent
// exact-profile drain witness. It means the preceding recorder reply AND exact
// recorder child terminal were known successful before the host persisted clean
// drain. It must never be inferred from this store's terminal bytes or Load.
// Missing/crashed/unknown host completion is false, even with a valid terminal.
type Consumption struct {
	PreviousHostDrainConfirmed bool
	Next                       journal.Scope
	NextBinding                Binding
	AttemptID                  string
}

// Record is the untrusted v1 storage projection. Field order determines its digest.
// It contains no credentials, provider content, clock or PID. Origin
// provenance is established by Capture(actual CleanRetirement), never journal
// replay. A persisted tag alone is not an origin proof.
type Record struct {
	Version     int
	Stage       Stage
	Origin      Origin
	Publication Publication
	Receipt     journal.RetirementReceipt
	ACK         *ACK
	Terminal    *Terminal
	Consumption *Consumption
}

// CopyRecord owns every mutable value before IO or callbacks.
func CopyRecord(r Record) Record {
	r.Receipt.Write = journal.CopyRetirement(r.Receipt.Write)
	if r.ACK != nil {
		a := *r.ACK
		r.ACK = &a
	}
	if r.Terminal != nil {
		t := *r.Terminal
		if t.ExitCode != nil {
			n := *t.ExitCode
			t.ExitCode = &n
		}
		r.Terminal = &t
	}
	if r.Consumption != nil {
		c := *r.Consumption
		r.Consumption = &c
	}
	return r
}

// SameRecord compares complete values: every field, the optional steps by their
// value, and an absent turn list apart from an empty one.
func SameRecord(a, b Record) bool {
	x, y := a.Receipt.Write, b.Receipt.Write
	return a.Version == b.Version && a.Stage == b.Stage && a.Origin == b.Origin && a.Publication == b.Publication &&
		a.Receipt.PublicationDigest == b.Receipt.PublicationDigest &&
		x.Scope == y.Scope && x.Root == y.Root && x.PreviousRevision == y.PreviousRevision && x.Revision == y.Revision &&
		(x.Turns == nil) == (y.Turns == nil) && slices.Equal(x.Turns, y.Turns) &&
		sameValue(a.ACK, b.ACK) && sameTerminal(a.Terminal, b.Terminal) && sameValue(a.Consumption, b.Consumption)
}

func sameTerminal(a, b *Terminal) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.ExitCode, y.ExitCode = nil, nil
	return x == y && sameValue(a.ExitCode, b.ExitCode)
}

func sameValue[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// HistoryKey selects a previously completed turn, not an active handle. Profile
// and owner are pinned by the CURRENT read lease, never selected by the request.
type HistoryKey struct {
	BackendGeneration string
	OperationID       string
}

// Head is the newest record of a handoff chain with its persisted digest.
type Head struct {
	Record *Record
	Digest [32]byte
	// EmptyRetirementChain is derived from the complete validated prefix ending
	// at this exact Record/Digest, including its retirement. It is false without
	// a record. It is neither persisted nor origin/host-drain proof.
	EmptyRetirementChain bool
}

// StoreMode is the closed choice of the trusted launcher between first
// provisioning and an existing store. Open never falls back to create.
type StoreMode string

const (
	StoreCreate StoreMode = "create"
	StoreOpen   StoreMode = "open"
)
