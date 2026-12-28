package dispatch

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// page is a labelled double of the turns' page.
type page struct {
	said      []string
	deadlines []uint64
	next      string
	queue     []string // answered before next
	full      bool
	nextErr   error
	sendErr   error
	asking    func() // during Next
	during    func()
	standing  func() // during Stand
	// at is where every turn stands, and seeErr what a look at its page answers.
	at       client.TurnStanding
	standErr error
	seeErr   error
}

func (p *page) Stand(ctx context.Context, _ string) (client.TurnStanding, error) {
	if ctx.Err() != nil {
		return client.TurnStanding{}, ctx.Err()
	}
	if p.standing != nil {
		p.standing()
	}
	return p.at, p.standErr
}

func (p *page) Observe(_ context.Context, handle string, deadline uint64) error {
	p.said, p.deadlines = append(p.said, "look "+handle), append(p.deadlines, deadline)
	return p.seeErr
}

func (p *page) Next(_ context.Context, deadline uint64) (string, bool, error) {
	p.said, p.deadlines = append(p.said, "next"), append(p.deadlines, deadline)
	if p.asking != nil {
		p.asking()
	}
	if len(p.queue) > 0 {
		handle := p.queue[0]
		p.queue = p.queue[1:]
		return handle, false, nil
	}
	return p.next, p.full, p.nextErr
}

func (p *page) Send(_ context.Context, handle string, deadline uint64) error {
	p.said, p.deadlines = append(p.said, "send "+handle), append(p.deadlines, deadline)
	if p.during != nil {
		p.during()
	}
	return p.sendErr
}

type ticking struct{ now uint64 }

func (c *ticking) NowMillis() uint64 { c.now += 1000; return c.now }

func sender(t *testing.T, turns *page) *Service {
	t.Helper()
	service, err := New(Dependencies{Gate: &sync.Mutex{}, Turns: turns, Clock: &ticking{}})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestAServiceNeedsAllItsPorts(t *testing.T) {
	whole := Dependencies{Gate: &sync.Mutex{}, Turns: &page{}, Clock: &ticking{}}
	for name, drop := range map[string]func(*Dependencies){
		"gate": func(d *Dependencies) { d.Gate = nil }, "turns": func(d *Dependencies) { d.Turns = nil }, "clock": func(d *Dependencies) { d.Clock = nil },
	} {
		parts := whole
		drop(&parts)
		if service, err := New(parts); service != nil || !errors.Is(err, ErrDependencies) {
			t.Error(name, err)
		}
	}
}
