package browser

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/pkg/envelope"
)

// mailbox counts what it is asked and hands out what a test says.
type mailbox struct {
	clientport.Mailbox
	handed   *clientport.Handout
	err      error
	asked    int
	gone     int
	deadline uint64
}

func (m *mailbox) FindNext(_ context.Context, deadlineMillis uint64) (*clientport.Handout, error) {
	m.asked++
	m.deadline = deadlineMillis
	return m.handed, m.err
}

func (m *mailbox) Disconnect() { m.gone++ }

func poll(t *testing.T, ctx context.Context, page *mailbox) *envelope.Outcome {
	t.Helper()
	out, err := served(t, page)["chat.browser.next"].Handle(ctx, envelope.Request{Body: json.RawMessage(`{"deadlineMillis":"9007199254740993"}`)})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAPollIsAnsweredInTheBytesOfTheWire(t *testing.T) {
	for want, handed := range map[string]*clientport.Handout{
		`{}`: nil,
		`{"command":{"commandId":"id","kind":"send","body":{"prompt":"a \u003cb\u003e 🪔","deadlineMillis":"103","limit":0}}}`: {
			ID:   "id",
			Kind: "send",
			Body: []byte(`{"prompt":"a \u003cb\u003e 🪔","deadlineMillis":"103","limit":0}`),
		},
	} {
		page := &mailbox{handed: handed}
		if out := poll(t, t.Context(), page); out.Status != "ok" || out.Code != "" || string(out.Data) != want {
			t.Errorf("%+v %s", out, out.Data)
		}
		if page.asked != 1 || page.deadline != 9007199254740993 {
			t.Error(page.asked, page.deadline)
		}
	}
}

func TestAPollThatCannotBeAnsweredIsUnavailable(t *testing.T) {
	left, leave := context.WithCancel(t.Context())
	leave()
	for name, c := range map[string]struct {
		ctx   context.Context
		asked int
	}{
		"refused":              {t.Context(), 1},
		"left before it began": {left, 0},
	} {
		page := &mailbox{err: errors.New("closed")}
		if out := poll(t, c.ctx, page); out.Status != "unavailable" || out.Code != "browser_exchange_unavailable" || out.Data != nil || page.asked != c.asked {
			t.Error(name, out, page.asked)
		}
	}
}

func TestTheEndOfThePipeIsToldToThePage(t *testing.T) {
	page := &mailbox{}
	methods := served(t, page)
	if page.gone != 0 {
		t.Fatal("told before the end")
	}
	methods["chat.browser.next"].PeerGone()
	if page.gone != 1 || page.asked != 0 {
		t.Fatal(page.gone, page.asked)
	}
}
