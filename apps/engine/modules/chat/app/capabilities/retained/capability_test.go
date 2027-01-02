package retained

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

const (
	action  = "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11"
	address = "https://chatgpt.com/c/12345678-abcd"
)

// disk is the record as a store holds it; answer is what its next changes say.
type disk struct {
	record  *conversation.Record
	answer  repoport.SavedConversationWrite
	failure error
	loads   int
	saves   int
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
	held       operation.Record
	found      bool
	unread     error
	undropped  error
	dismissals int
}

func (l *ledger) FindRecord(context.Context) (*operation.Record, error) {
	if !(l.found) {
		return nil, l.unread
	}
	value := l.held
	return &value, l.unread
}

func (l *ledger) Dismiss(context.Context) (*capabilityport.DismissResult, error) {
	l.dismissals++
	if l.undropped != nil || !operation.Unsettled(l.held, l.found) {
		return &capabilityport.DismissResult{
			Record:    operation.Record{},
			Dismissed: "",
		}, l.undropped
	}
	l.held.Phase = operation.Acknowledged
	return &capabilityport.DismissResult{
		Record:    l.held,
		Dismissed: l.held.ID,
	}, nil
}

func (d *disk) FindSavedConversation(context.Context) (*conversation.Record, error) {
	d.loads++
	if d.failure != nil {
		return nil, d.failure
	}
	return d.record, nil
}

// What could not be read is moved away with the record.
func (d *disk) SetAsideConversation(context.Context) repoport.SavedConversationWrite {
	d.asides++
	if d.answer != repoport.SavedConversationRefused {
		d.kept, d.record, d.failure, d.untold = d.record, nil, nil, true
	}
	return d.answer
}

func (d *disk) HasUntoldConversation(context.Context) (bool, error) { return d.untold, d.unlisted }

func (d *disk) MarkConversationTold(context.Context) repoport.SavedConversationWrite {
	d.tellings++
	if d.answer != repoport.SavedConversationRefused {
		d.untold = false
	}
	return d.answer
}

// A change that is not proven may have happened: it does here.
func (d *disk) SaveConversation(_ context.Context, record conversation.Record) repoport.SavedConversationWrite {
	d.saves++
	if d.answer != repoport.SavedConversationRefused {
		d.record = &record
	}
	return d.answer
}

func (d *disk) DeleteConversation(context.Context) repoport.SavedConversationWrite {
	d.saves++
	if d.answer != repoport.SavedConversationRefused {
		d.record = nil
	}
	return d.answer
}

type stopped struct{}

func (stopped) Now() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) }
func (stopped) After(clientport.AfterParams) clientport.Alarm {
	return nil
}

type silent struct{}

func (silent) Println(...any) {}

type outcome struct {
	unknown bool
	changed chan struct{}
	err     error
}

func (o outcome) Observe(context.Context) (*peerport.ObserveResult, error) {
	return &peerport.ObserveResult{
		Unknown: o.unknown,
		Changed: o.changed,
	}, o.err
}

// lane is the read-only task's slot: busy refuses it, held is what it keeps and
// released says what a command left.
type lane struct {
	held     *capabilityport.Preview
	busy     bool
	released []*capabilityport.Preview
}

func (l *lane) FindAndHold() (*capabilityport.Preview, error) {
	if l.busy {
		return nil, domain.ErrPreviewBusy
	}
	return l.held, nil
}

func (l *lane) Release(held *capabilityport.Preview) { l.released = append(l.released, held) }

func stored() *conversation.Record {
	return &conversation.Record{
		State:       conversation.RecordRetained,
		OperationID: action,
		Address:     address,
		UpdatedAt:   "2026-12-22T10:00:00.000Z",
	}
}

// started is one run of the app over the disk.
func started(t *testing.T, d *disk) *Capability {
	t.Helper()
	service, err := New(Deps{
		Previews: &lane{},
		Settings: outcome{changed: make(chan struct{})},
		Gate:     new(sync.Mutex),
		Records:  d,
		Shared:   &d.shared,
		Clock:    stopped{},
		Log:      silent{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func written(record *conversation.Record) *disk {
	return &disk{
		record: record,
		answer: repoport.SavedConversationWritten,
	}
}

func TestNewNeedsEveryPort(t *testing.T) {
	whole := Deps{
		Previews: &lane{},
		Settings: outcome{changed: make(chan struct{})},
		Gate:     new(sync.Mutex),
		Records:  &disk{},
		Shared:   &ledger{},
		Clock:    stopped{},
		Log:      silent{},
	}
	for name, without := range map[string]func(*Deps){
		"reserve":  func(p *Deps) { p.Previews = nil },
		"settings": func(p *Deps) { p.Settings = nil },
		"gate":     func(p *Deps) { p.Gate = nil },
		"records":  func(p *Deps) { p.Records = nil },
		"shared":   func(p *Deps) { p.Shared = nil },
		"clock":    func(p *Deps) { p.Clock = nil },
		"log":      func(p *Deps) { p.Log = nil },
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
		return conversation.Known{
			State:      state,
			Continuity: "not_observed",
		}
	case "retained":
		return conversation.Known{
			State:      state,
			Continuity: state,
		}
	case "review_required":
		return conversation.Known{
			State:      state,
			Continuity: state,
			Refusal:    "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
		}
	}
	return conversation.Known{
		State:      "unavailable",
		Continuity: "unavailable",
		Refusal:    "CHATGPT_CONVERSATION_STATE_FAILED",
	}
}
