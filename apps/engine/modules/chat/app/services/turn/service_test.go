package turn

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// A missing dependency would only show at the first admission, after its operation
// was spent.
func TestNewRefusesAMissingDependency(t *testing.T) {
	whole := newRegistry(t).parts
	for name, drop := range map[string]func(*Dependencies){
		"conversations": func(d *Dependencies) { d.Conversations = nil },
		"profile":       func(d *Dependencies) { d.ProfileID = "" },
		"backend":       func(d *Dependencies) { d.BackendGeneration = "" },
		"owner":         func(d *Dependencies) { d.OwnerID = "" },
		"resolver":      func(d *Dependencies) { d.Resolver = nil },
		"owners":        func(d *Dependencies) { d.Owners = nil },
		"consent":       func(d *Dependencies) { d.Consent = nil },
		"clock":         func(d *Dependencies) { d.Clock = nil },
		"new id":        func(d *Dependencies) { d.NewID = nil },
		"gate":          func(d *Dependencies) { d.Gate = nil },
		"pages":         func(d *Dependencies) { d.Pages = nil },
	} {
		parts := whole
		drop(&parts)
		if s, err := New(parts); s != nil || err != errDependencies {
			t.Fatal(name, s, err)
		}
	}
}

// retained counts the retained turns and the operations spent.
type retained struct{ Retained, Claimed int }

func (r *registry) counts(t *testing.T) retained {
	t.Helper()
	r.parts.Gate.Lock()
	defer r.parts.Gate.Unlock()
	return retained{Retained: len(r.entries), Claimed: r.used.Len()}
}

// page is a labelled double of the turns' page: it answers the question for a page
// and stands behind every turn that sender retains.
type page struct {
	said      []string
	deadlines []uint64
	next      string
	queue     []string // answered before next
	full      bool
	nextErr   error
	sendErr   error
	asking    func() // during the question
	during    func()
	standing  func() // while the state is read
	// at is where every turn stands, and seeErr what a look at its page answers.
	at       standing
	standErr error
	seeErr   error
	// ended is the context of the last Send as it was when the Send returned.
	ended error
}

// standing is where a turn stands between its page steps. Busy: work in flight
// holds the question off.
type standing struct{ Busy, Ended, Unsent, Released, Unknown bool }

func (p *page) PrepareNext(_ context.Context, deadline uint64) (*turn.TurnBinding, error) {
	p.said, p.deadlines = append(p.said, "next"), append(p.deadlines, deadline)
	if p.asking != nil {
		p.asking()
	}
	if len(p.queue) > 0 {
		handle := p.queue[0]
		p.queue = p.queue[1:]
		return &turn.TurnBinding{TurnID: handle}, nil
	}
	if p.full {
		return nil, capability.ErrFull
	}
	if p.nextErr != nil && !errors.Is(p.nextErr, client.ErrNotHandedOut) {
		return nil, p.nextErr
	}
	return &turn.TurnBinding{TurnID: p.next}, p.nextErr
}

func (*page) Create(context.Context, domainconversation.Input) (capability.LiveConversation, error) {
	return nil, errStep
}

func (*page) CreateAuthorized(context.Context, domainconversation.Input, capability.SendAuthorization) (capability.LiveConversation, error) {
	return nil, errStep
}

func (*page) Follow(context.Context, capability.LiveConversation, domainconversation.Input) (capability.LiveConversation, error) {
	return nil, errStep
}

// paged is the conversation of one turn over that page.
type paged struct {
	capability.LiveConversation
	page   *page
	handle string
}

func (l paged) Admission() (turn.TurnBinding, bool) { return turn.TurnBinding{TurnID: l.handle}, true }

func (l paged) WithConversation(ctx context.Context, inspect func(domainconversation.State) error) error {
	p := l.page
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if p.standing != nil {
		p.standing()
	}
	if p.standErr != nil {
		return p.standErr
	}
	if p.at.Busy {
		return capability.ErrBusy
	}
	state := domainconversation.State{HasResult: p.at.Ended, Unsent: p.at.Unsent, Released: p.at.Released}
	if p.at.Unknown {
		state.Phase = string(turn.Unknown)
	}
	return inspect(state)
}

func (l paged) Observe(_ context.Context, deadline uint64) error {
	p := l.page
	p.said, p.deadlines = append(p.said, "look "+l.handle), append(p.deadlines, deadline)
	return p.seeErr
}

func (l paged) Send(ctx context.Context, deadline uint64) error {
	p := l.page
	p.said, p.deadlines = append(p.said, "send "+l.handle), append(p.deadlines, deadline)
	if p.during != nil {
		p.during()
	}
	p.ended = ctx.Err()
	return p.sendErr
}

type ticking struct{ now uint64 }

func (c *ticking) NowMillis() uint64 { c.now += 1000; return c.now }

// sender is one service whose turns all stand behind turns.
func sender(t *testing.T, turns *page) *Service {
	t.Helper()
	service := newRegistry(t).Service
	service.parts.Conversations, service.parts.Clock = turns, &ticking{}
	for _, handle := range []string{"turn", "older", "other", "one", "two", "first", "second"} {
		r := Registry{Turns: service}
		if err := r.Retain(handle, turn.TurnBinding{TurnID: handle}, paged{page: turns, handle: handle}, nil); err != nil {
			t.Fatal(err)
		}
	}
	return service
}

func TestAServiceNeedsAllItsPorts(t *testing.T) {
	whole := newRegistry(t).parts
	for name, drop := range map[string]func(*Dependencies){
		"pages": func(d *Dependencies) { d.Pages = nil }, "turns": func(d *Dependencies) { d.Conversations = nil }, "clock": func(d *Dependencies) { d.Clock = nil },
	} {
		parts := whole
		drop(&parts)
		if service, err := New(parts); service != nil || !errors.Is(err, errDependencies) {
			t.Error(name, err)
		}
	}
}

func TestAnUnknownHandleReachesNothing(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	for name, call := range map[string]func() error{
		"send":    func() error { return r.sendPage(ctx, "none", 0) },
		"observe": func() error { return r.look(ctx, "none", 0) },
		"result":  func() error { _, err := r.Read(ctx, ReadQuery{Handle: "none"}); return err },
		"events":  func() error { _, err := r.Events(ctx, EventsQuery{Handle: "none"}); return err },
		"state":   func() error { _, err := r.State(ctx, StateQuery{Handle: "none"}); return err },
		"ack":     func() error { _, err := r.Acknowledge(ctx, AcknowledgeCommand{Handle: "none"}); return err },
		"frame":   func() error { _, err := r.AcknowledgeFrame(ctx, AcknowledgeFrameCommand{Handle: "none"}); return err },
		"retain":  func() error { return r.views.Retain("none", turn.TurnBinding{}, nil, nil) },
	} {
		if err := call(); err != ErrHandleRefused {
			t.Fatal(name, err)
		}
	}
}

// Every use of a retained turn can take as long as its page does. None of them may
// hold off the admission or the read of another turn.
func TestNoUseOfARetainedTurnHoldsTheRegistry(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	var ran []string
	live := &scriptedLive{step: func(_ context.Context, call string) { ran = append(ran, call); r.free(t, call) }}
	before := func(context.Context) error { ran = append(ran, "check"); r.free(t, "check"); return nil }
	if err := r.views.Retain("live", turn.TurnBinding{}, live, before); err != nil {
		t.Fatal(err)
	}
	r.chats.prepared = &turn.TurnBinding{}
	r.chats.preparing = func() { ran = append(ran, "prepare"); r.free(t, "prepare") }
	send := r.sendPage(ctx, "live", 0)
	observe := r.look(ctx, "live", 0)
	_, read := r.Read(ctx, ReadQuery{Handle: "live"})
	_, events := r.Events(ctx, EventsQuery{Handle: "live"})
	_, state := r.State(ctx, StateQuery{Handle: "live"})
	_, ack := r.Acknowledge(ctx, AcknowledgeCommand{Handle: "live"})
	_, frame := r.AcknowledgeFrame(ctx, AcknowledgeFrameCommand{Handle: "live"})
	_, _, next := r.next(ctx, 0)
	if err := errors.Join(send, observe, read, events, state, ack, frame, next); err != nil || len(ran) != 9 {
		t.Fatal(err, ran)
	}
}
