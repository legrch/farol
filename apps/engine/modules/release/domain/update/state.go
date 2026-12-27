// Package update is the installed updater as a pure state machine: one value
// holds the whole lifetime, one input goes in, and the next value, the port
// calls to make and the finished commands come out. It has no clock, lock,
// goroutine or I/O; its owner, app/services/update, serializes inputs and has
// the effects performed.
package update

import "slices"

// Ports lists the optional ports of one lifetime. A missing port means off or
// unsupported, not silent.
type Ports struct {
	ReadAutomatic   bool
	WriteAutomatic  bool
	ReadOnQuit      bool
	WriteOnQuit     bool
	Notice          bool
	NoticeSeen      bool
	FailureResolved bool
	PrepareLocal    bool
	ApplyOnQuit     bool
}

// State is one updater lifetime. Reduce never changes the value it is given.
type State struct {
	ports       Ports
	generation  string
	readySerial uint64
	// issued numbers effects and candidates.
	issued uint64

	view          View
	versioned     bool
	noticeVersion string
	failureReused bool
	noticeBlocked string
	// abandoned is the code of the first write that may still land.
	abandoned      string
	automatic      Preference
	onQuit         Preference
	ready          Package
	retained       bool
	available      candidate
	initialized    bool
	deferredByUser bool
	checked        bool
	lastCheck      int64
	// limited is the end of the producer's limit: nothing is asked of it before.
	limited int64

	lane lane
	// write and seen run beside the lane.
	write write
	seen  seen

	scheduled     bool
	scheduledCall uint64
	wake          bool

	closed       bool
	closeDrained bool
	closeCode    string
	closers      []uint64
	quit         QuitState
	quitters     []uint64
}

// candidate is one discovery result. The serial tells a fresh discovery of the
// same build from the previous one.
type candidate struct {
	serial  uint64
	version string
	buildID string
}

type ticket struct {
	call    uint64
	command CommandKind
}

type operation uint8

const (
	initializing operation = iota + 1
	checking
	downloading
	skipping
	postponing
	restarting
	importing
	quitting
	// showing only publishes; a failure is the caller's.
	showing
)

type followKind uint8

const (
	nothing followKind = iota
	prepareAutomatic
	installIdle
	prepareManual
)

// follow is what the same command chain does after the lane is free.
type follow struct {
	kind     followKind
	enabled  bool
	previous uint64
}

// lane is the single exclusive operation. wait is its one outstanding effect.
type lane struct {
	busy   bool
	ticket ticket
	op     operation
	follow follow
	wait   Effect
	after  phaseAfter
	shown  View
	// sent is set once the operation's own effect left; a failure before that
	// restores the previous view, a failure after it is unknown.
	sent      bool
	previous  View
	expected  candidate
	replacing bool
	original  Package
	staged    Package
	confirmed string
	// blocked is the block an install when idle passed, restored if its consent
	// is withdrawn.
	blocked   string
	checkedAt int64
	transfer  transfer
}

// NewOwner scopes displayed choices to one nonempty, host-issued lifetime.
// A generation must never be reused by a successor.
func NewOwner(ports Ports, generation string) (State, bool) {
	if generation == "" {
		return State{}, false
	}
	state := New(ports)
	state.generation = generation
	return state, true
}

// New returns a lifetime that is not initialized.
func New(ports Ports) State {
	state := State{
		ports:         ports,
		view:          View{Phase: Idle},
		failureReused: true,
		automatic:     Preference{Status: Confirmed},
		onQuit:        Preference{Status: Confirmed, Scope: OnNormalQuit},
		quit:          QuitState{Status: QuitIdle},
	}
	if ports.ReadAutomatic {
		state.automatic = blockedPreference("UPDATE_AUTOMATIC_PREFERENCE_NOT_LOADED")
	}
	if ports.ReadOnQuit {
		state.onQuit = blockedPreference("UPDATE_QUIT_PREFERENCE_NOT_LOADED")
	}
	return state
}

// turn applies one input to a private copy of the state.
type turn struct {
	State
	now Clock
	out Output
}

// Reduce applies one input at the given clock reading.
func Reduce(state State, now Clock, input Input) (State, Output) {
	t := &turn{State: state, now: now}
	t.closers = slices.Clone(state.closers)
	t.quitters = slices.Clone(state.quitters)
	var rejection Rejection
	switch value := input.(type) {
	case Command:
		if state.generation != "" && value.Call != 0 && (value.Kind == Download || value.Kind == Skip || value.Kind == Later) {
			if value.Offer == "" || value.Offer != state.View().Offer {
				// Complete the stale call without waking a timer or draining a lane.
				return state, Output{Completed: []Completion{{Call: value.Call, Command: value.Kind}}}
			}
		}
		rejection = t.command(value)
	case Reply:
		rejection = t.reply(value)
	case Report:
		rejection = t.report(value)
	case Leaving:
		rejection = t.leaving(value)
	default:
		rejection = Unsupported
	}
	if rejection != Applied {
		return state, Output{Rejection: rejection}
	}
	t.wakeAutomatic()
	t.drain()
	return t.State, t.out
}

func (t *turn) command(command Command) Rejection {
	if command.Call == 0 {
		return Unsupported
	}
	ticket := ticket{command.Call, command.Kind}
	switch command.Kind {
	case Initialize:
		t.initialize(ticket)
	case Check:
		t.check(ticket, command.Manual, follow{})
	case ManualCheck:
		t.check(ticket, true, follow{
			kind:     prepareManual,
			enabled:  t.automaticEnabled(),
			previous: t.available.serial,
		})
	case ScheduledCheck:
		t.schedule(ticket)
	case Download:
		t.download(ticket, follow{})
	case Skip:
		t.skip(ticket)
	case Later:
		t.later(ticket)
	case Restart:
		t.restart(ticket, false, "")
	case ConfirmRestart:
		t.restart(ticket, true, command.Version)
	case PrepareLocal:
		t.prepareLocal(ticket, command.Replacing, command.BuildID)
	case Close:
		t.close(ticket)
	case ApplyOnQuit:
		t.applyOnQuit(ticket, command.Request, command.Eligibility)
	case Acknowledge:
		t.acknowledge(ticket, command.Key)
	case SetAutomatic:
		t.setAutomatic(ticket, command.Enabled, command.Scope)
	case SetOnQuit:
		t.setOnQuit(ticket, command.Enabled)
	default:
		return Unsupported
	}
	return Applied
}

func (t *turn) reply(reply Reply) Rejection {
	var outstanding Effect
	for _, effect := range []Effect{t.lane.wait, t.write.wait, t.seen.wait} {
		if effect.ID != 0 && effect.ID == reply.Effect {
			outstanding = effect
		}
	}
	if outstanding.ID == 0 {
		return NotOutstanding
	}
	if !accepts(outstanding.Kind, reply.Answer) {
		return Mismatched
	}
	switch outstanding.Kind {
	case WriteAutomatic, WriteQuitPreference:
		t.written(reply.Answer)
	case MarkSeen:
		t.acknowledged(reply.Answer)
	default:
		t.lane.wait = Effect{}
		t.resume(outstanding.Kind, reply.Answer)
	}
	return Applied
}

// resume continues the lane with the answer to its effect.
func (t *turn) resume(kind EffectKind, answer Answer) {
	switch kind {
	case Publish:
		_, lost := answer.(Lost)
		t.presented(!lost)
	case ResolveFailure:
		t.resolved(answer)
	case DescribeNotice:
		t.described(answer)
	case ReadQuitPreference:
		t.readOnQuit(answer)
	case ReadAutomatic:
		t.readAutomatic(answer)
	case RecoverRetained:
		t.recovered(answer)
	case Discover:
		t.discovered(answer)
	case Transfer:
		t.downloaded(answer)
	case Import:
		t.imported(answer)
	case Retain:
		t.retainedAnswer(answer)
	case SkipBuild:
		t.skipped(answer)
	case DeferBuild:
		t.postponed(answer)
	case Apply:
		t.restarted(answer)
	case ApplyQuitting:
		t.quitAnswered(answer)
	}
}

func (t *turn) issue(effect Effect) Effect {
	t.issued++
	effect.ID = t.issued
	t.out.Effects = append(t.out.Effects, effect)
	return effect
}

func (t *turn) tell(effect Effect) {
	t.out.Effects = append(t.out.Effects, effect)
}

// send issues the lane's next effect.
func (t *turn) send(effect Effect) {
	t.lane.wait = t.issue(effect)
}

// complete reports a command to its caller. Work the machine started on its own
// has no call and reports nothing.
func (t *turn) complete(completion Completion) {
	if completion.Call != 0 {
		t.out.Completed = append(t.out.Completed, completion)
	}
}

func (t *turn) done(ticket ticket) {
	t.complete(Completion{Call: ticket.call, Command: ticket.command})
}

func (t *turn) fail(ticket ticket) {
	t.complete(Completion{Call: ticket.call, Command: ticket.command, Failed: true})
}

func (t *turn) begin(op operation, ticket ticket) {
	t.lane = lane{busy: true, op: op, ticket: ticket}
}

// finish frees the lane, reports its command and runs what follows it. A failed
// command ends its chain.
func (t *turn) finish(failed bool) {
	ended := t.lane
	t.lane = lane{}
	if failed {
		t.fail(ended.ticket)
		t.endSchedule(true)
		return
	}
	t.done(ended.ticket)
	switch ended.follow.kind {
	case prepareAutomatic:
		t.prepareCandidate()
	case installIdle:
		t.installWhenIdle()
	case prepareManual:
		if ended.follow.enabled && t.available.serial != ended.follow.previous {
			t.prepare(t.available)
		}
	}
	t.endSchedule(false)
}

// closing covers Close and a claimed Quit: after either no new work starts.
func (t *turn) closing() bool {
	return t.closed || t.quit.Status != QuitIdle
}
