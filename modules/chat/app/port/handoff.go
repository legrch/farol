package port

import "context"

// HandoffBinding is pinned by trusted boot/host before spawn. Roots identify
// physical directories, not paths selected by a transport request.
type HandoffBinding struct {
	ProfileID, BackendGeneration, BuildID, HostLifetimeID, ChildLaunchID string
	ParentRoot, ChatRoot                                                 JournalRoot
}

// HandoffPublication identifies the actual origin receipt independently of the
// handoff ID and of the subsequent persistence head digest.
type HandoffPublication struct {
	Binding       HandoffBinding
	HandoffID     string
	ReceiptDigest [32]byte
}

type HandoffStage string

const (
	HandoffCaptured     HandoffStage = "ORIGIN_CAPTURED"
	HandoffAcknowledged HandoffStage = "HOST_ACKNOWLEDGED"
	HandoffTerminated   HandoffStage = "CHILD_TERMINATED"
	HandoffConsumed     HandoffStage = "SUCCESSOR_CONSUMED"
)

type HandoffOrigin string

const HandoffLiveOwner HandoffOrigin = "LIVE_OWNER_CALLBACK"

// HandoffACK is a distinct explicit initiating-host acknowledgement. It is not
// a result ACK, transport write, receipt read or descriptor-close observation.
type HandoffACK struct{ Publication HandoffPublication }

type HandoffStopMode string

const (
	HandoffGracefulStop HandoffStopMode = "GRACEFUL_STOP"
	HandoffForcedStop   HandoffStopMode = "FORCED_STOP"
)

type HandoffTerminalKind string

const HandoffNormalExit HandoffTerminalKind = "NORMAL_EXIT"

// KnownACKDigest must be the head returned by durable Acknowledge, retained by
// the initiating host before observing its exact child. EOF/PID absence have no
// representation here. Only trusted host mechanics may supply this observation.
type HandoffTerminal struct {
	Publication    HandoffPublication
	KnownACKDigest [32]byte
	Kind           HandoffTerminalKind
	StopMode       HandoffStopMode
	ExitCode       *int
	Signal         string
}

// PreviousHostDrainConfirmed is supplied only by the trusted host's independent
// exact-profile drain witness. It means the preceding recorder reply AND exact
// recorder child terminal were known successful before the host persisted clean
// drain. It must never be inferred from this store's terminal bytes or Load.
// Missing/crashed/unknown host completion is false, even with a valid terminal.
type HandoffConsumption struct {
	PreviousHostDrainConfirmed bool
	Next                       JournalScope
	NextBinding                HandoffBinding
	AttemptID                  string
}

// HandoffRecord contains no credentials, provider content, clock or PID. Origin
// provenance is established by Capture(actual CleanRetirement), never journal
// replay. A persisted tag alone is not an origin proof.
type HandoffRecord struct {
	Version     int
	Stage       HandoffStage
	Origin      HandoffOrigin
	Publication HandoffPublication
	Receipt     RetirementReceipt
	ACK         *HandoffACK
	Terminal    *HandoffTerminal
	Consumption *HandoffConsumption
}

type HandoffHead struct {
	Record *HandoffRecord
	Digest [32]byte
	// EmptyRetirementChain is derived from the complete validated prefix ending
	// at this exact Record/Digest, including its retirement. It is false without
	// a record. It is neither persisted nor origin/host-drain proof.
	EmptyRetirementChain bool
}

// CopyHandoff owns every mutable value before IO or callbacks.
func CopyHandoff(r HandoffRecord) HandoffRecord {
	r.Receipt.Write = CopyRetirement(r.Receipt.Write)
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

// HandoffRules are the handoff owner's canonical record rules. The composition
// root gives them to the store, which judges no record or transition itself.
type HandoffRules interface {
	// Validate accepts one closed persisted record.
	Validate(HandoffRecord) error
	// ValidateTransition accepts only the adjacent durable step after previous,
	// which has previousDigest.
	ValidateTransition(previous *HandoffRecord, previousDigest [32]byte, next HandoffRecord) error
}

// HandoffStore is the consumer-owned persistence seam. Publish compares exact
// prior bytes and durably publishes one transition; it never retries. A nil,
// mismatched, late or errored reply is uncertain, not permission to repeat.
// Load returns an empty head only for a qualified never-used store. Existing
// incomplete/unknown records must fail closed across process boundaries.
// Load and Publish derive EmptyRetirementChain from that same validated head.
// The Terminated transition is published only through Prepare: Publish refuses
// it, because it is complete only once the host has confirmed its reply.
// Append and read independently refuse a cross-build consumption unless its
// current receipt and every retirement in the preceding prefix are empty.
// Boot injects the native adapter at the exact approved physical roots; a memory
// fixture is not native authority. Store IO occurs outside the origin's gate.
type HandoffStore interface {
	// Guard supplies dedicated service serialization, not the live origin gate.
	Guard() Gate
	// Digest is deterministic, bounded and performs no IO or origin reentry.
	Digest(HandoffRecord) ([32]byte, error)
	// Fence makes late/lost caller outcomes sticky across repository lifetimes.
	// It is one-shot; failure grants no retry or alternate storage.
	Fence(context.Context) error
	Load(context.Context) (*HandoffHead, error)
	Publish(context.Context, [32]byte, HandoffRecord) (*HandoffHead, error)
	// Prepare compares exact prior bytes as Publish does and durably writes a
	// Terminated transition as a provisional step, without completing it.
	Prepare(context.Context, [32]byte, HandoffRecord) (HandoffPreparation, error)
}

// HandoffPreparation is one provisional Terminated step. Until it is finalized
// every reader of the store, in this process or any later one, refuses it as
// unknown. Exactly one of Finalize and Abandon settles it; neither is retried.
type HandoffPreparation interface {
	// Finalize completes the step over the still unchanged prefix and returns
	// its durable head. Any failure leaves the store unknown.
	Finalize(context.Context) (*HandoffHead, error)
	// Abandon releases the step incomplete and fences the store.
	Abandon(context.Context) error
}
