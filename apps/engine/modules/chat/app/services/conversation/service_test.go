package conversation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	ledgerrules "github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
)

const (
	operation = "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11"
	address   = "https://chatgpt.com/c/12345678-abcd"
)

// disk is the record as a store holds it; answer is what its next changes say.
type disk struct {
	record       *conversation.Record
	answer       repo.SavedConversationWrite
	failure      error
	loads, saves int
	// asides counts what was set aside; kept is the record of the last one.
	asides int
	kept   *conversation.Record
	// untold is what was set aside and not told of; tellings counts the calls
	// that keep it as told.
	untold   bool
	unlisted error
	tellings int
	// The ledger's shared operation beside the record.
	shared ledger
}

// ledger is the shared operation as its owner answers for it.
type ledger struct {
	held              ledgerrules.Record
	found             bool
	unread, undropped error
	dismissals        int
}

func (l *ledger) Read(context.Context) (ledgerrules.Record, bool, error) {
	return l.held, l.found, l.unread
}

func (l *ledger) Dismiss(context.Context) (ledgerrules.Record, string, error) {
	l.dismissals++
	if l.undropped != nil || !ledgerrules.Unsettled(l.held, l.found) {
		return ledgerrules.Record{}, "", l.undropped
	}
	l.held.Phase = ledgerrules.Acknowledged
	return l.held, l.held.ID, nil
}

func (d *disk) Load(context.Context) (*conversation.Record, error) {
	d.loads++
	if d.failure != nil {
		return nil, d.failure
	}
	return d.record, nil
}

// What could not be read is moved away with the record.
func (d *disk) SetAside(context.Context) repo.SavedConversationWrite {
	d.asides++
	if d.answer != repo.SavedConversationRefused {
		d.kept, d.record, d.failure, d.untold = d.record, nil, nil, true
	}
	return d.answer
}

func (d *disk) Untold(context.Context) (bool, error) { return d.untold, d.unlisted }

func (d *disk) Told(context.Context) repo.SavedConversationWrite {
	d.tellings++
	if d.answer != repo.SavedConversationRefused {
		d.untold = false
	}
	return d.answer
}

// A change that is not proven may have happened: it does here.
func (d *disk) Save(_ context.Context, record conversation.Record) repo.SavedConversationWrite {
	d.saves++
	if d.answer != repo.SavedConversationRefused {
		d.record = &record
	}
	return d.answer
}

func (d *disk) Clear(context.Context) repo.SavedConversationWrite {
	d.saves++
	if d.answer != repo.SavedConversationRefused {
		d.record = nil
	}
	return d.answer
}

type stopped struct{}

func (stopped) Now() time.Time                           { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) }
func (stopped) After(time.Duration, func()) client.Alarm { return nil }

type silent struct{}

func (silent) Println(...any) {}

type outcome struct {
	unknown bool
	changed chan struct{}
	err     error
}

func (o outcome) Observe(context.Context) (bool, <-chan struct{}, error) {
	return o.unknown, o.changed, o.err
}

// lane is the read-only task's slot: busy refuses it, held is what it keeps and
// released says what a command left.
type lane struct {
	held     *capability.Preview
	busy     bool
	released []*capability.Preview
}

func (l *lane) Take() (*capability.Preview, error) {
	if l.busy {
		return nil, read.ErrBusy
	}
	return l.held, nil
}

func (l *lane) Release(held *capability.Preview) { l.released = append(l.released, held) }

func stored() *conversation.Record {
	return &conversation.Record{State: conversation.RecordRetained, OperationID: operation, Address: address, UpdatedAt: "2026-12-22T10:00:00.000Z"}
}

// started is one run of the app over the disk.
func started(t *testing.T, d *disk) *Service {
	t.Helper()
	service, err := New(Dependencies{Previews: &lane{}, Settings: outcome{changed: make(chan struct{})}, Gate: new(sync.Mutex), Records: d, Shared: &d.shared, Clock: stopped{}, Log: silent{}})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func written(record *conversation.Record) *disk {
	return &disk{record: record, answer: repo.SavedConversationWritten}
}

func TestNewNeedsEveryPort(t *testing.T) {
	whole := Dependencies{Previews: &lane{}, Settings: outcome{changed: make(chan struct{})}, Gate: new(sync.Mutex), Records: &disk{}, Shared: &ledger{}, Clock: stopped{}, Log: silent{}}
	for name, without := range map[string]func(*Dependencies){
		"reserve":  func(p *Dependencies) { p.Previews = nil },
		"settings": func(p *Dependencies) { p.Settings = nil },
		"gate":     func(p *Dependencies) { p.Gate = nil },
		"records":  func(p *Dependencies) { p.Records = nil },
		"shared":   func(p *Dependencies) { p.Shared = nil },
		"clock":    func(p *Dependencies) { p.Clock = nil },
		"log":      func(p *Dependencies) { p.Log = nil },
	} {
		parts := whole
		without(&parts)
		if service, err := New(parts); service != nil || !errors.Is(err, errDependencies) {
			t.Error(name, service, err)
		}
	}
}

// What is told of a profile that knows nothing, of none, of a retained one and
// of one to review.
func told(state conversation.View) conversation.Known {
	switch state {
	case "new":
		return conversation.Known{State: state, Continuity: "not_observed"}
	case "retained":
		return conversation.Known{State: state, Continuity: state}
	case "review_required":
		return conversation.Known{State: state, Continuity: state, Refusal: "CHATGPT_CONVERSATION_REVIEW_REQUIRED"}
	}
	return conversation.Known{State: "unavailable", Continuity: "unavailable", Refusal: "CHATGPT_CONVERSATION_STATE_FAILED"}
}
