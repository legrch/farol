package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The words and bytes of every answer are held against the JavaScript server in
// tests/integration/computer. Here are the states.
type spoken struct {
	*protocol
	sent      []string
	troubles  int
	called    []string
	cancelled []string
}

func speaking() *spoken {
	s := &spoken{}
	s.protocol = &protocol{schemas: newSchemas(), tools: []string{"tool"}, listed: "[]",
		send: func(line string) { s.sent = append(s.sent, line) }, trouble: func() { s.troubles++ },
		call: func(id, name string, arguments []byte, stamped bool) {
			s.called = append(s.called, fmt.Sprint(id, name, string(arguments), stamped))
		},
		cancel: func(id string) { s.cancelled = append(s.cancelled, id) }}
	return s
}

func (s *spoken) hear(lines ...string) {
	for _, line := range lines {
		s.take(read([]byte(line)))
	}
}

const envelope = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`

func said(id, method, params string) string {
	if id != "" {
		id = `"id":` + id + `,`
	}
	return `{"jsonrpc":"2.0",` + id + `"method":"` + method + `","params":{` + params + `}}`
}

func TestTheFirstMessageSettlesTheEra(t *testing.T) {
	for _, c := range []struct {
		name     string
		lines    []string
		era      era
		troubles int
	}{
		{"a request without a claim", []string{said("1", "ping", "")}, older, 0},
		{"a notification without a claim", []string{said("", "x", "")}, older, 0},
		{"a request with one", []string{said("1", "tools/list", envelope)}, newer, 0},
		{"a wrong envelope", []string{said("1", "tools/list", `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}`)}, opening, 0},
		{"a wrong envelope of a notification", []string{said("", "x", `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}`)}, opening, 1},
		{"another version", []string{said("1", "ping", strings.Replace(envelope, "2026-07-28", "2027-01-01", 1))}, opening, 1},
		{"a response", []string{`{"jsonrpc":"2.0","id":1,"result":{}}`}, opening, 1},
		{"no message", []string{`[]`, `nonsense`}, opening, 1},
		{"a probe", []string{said("1", "server/discover", envelope), said("", "x", envelope)}, opening, 0},
		{"a probe, then the older era", []string{said("1", "server/discover", envelope), said("2", "initialize", "")}, older, 0},
		{"a probe, then the newer era", []string{said("1", "server/discover", envelope), said("2", "tools/list", envelope)}, newer, 0},
		{"a handshake after the newer era", []string{said("1", "tools/list", envelope), said("2", "initialize", "")}, newer, 1},
	} {
		s := speaking()
		s.hear(c.lines...)
		if s.era != c.era || s.troubles != c.troubles {
			t.Error(c.name, s.era, s.troubles, s.sent)
		}
	}
}

func TestCallsAndCancellationsReachTheirOwner(t *testing.T) {
	s := speaking()
	s.hear(said("1", "tools/call", `"name":"tool"`), said(`"b"`, "tools/call", `"name":"tool","arguments":{"a":1}`),
		said("2", "tools/call", `"name":"other"`),
		said("", "notifications/cancelled", `"requestId":1`), said("", "notifications/cancelled", `"requestId":0`),
		said("", "notifications/cancelled", `"requestId":1,"reason":5`), said("", "other", `"requestId":1`))
	if !slices.Equal(s.called, []string{"1tool{}false", `"b"tool{"a":1}false`}) || !slices.Equal(s.cancelled, []string{"1"}) || len(s.sent) != 1 {
		t.Fatal(s.called, s.cancelled, s.sent)
	}
	s = speaking()
	s.hear(said("1", "tools/call", `"name":"tool",`+envelope))
	if !slices.Equal(s.called, []string{"1tool{}true"}) {
		t.Fatal(s.called)
	}
}

func TestSubscriptionsAreBoundedAndEnded(t *testing.T) {
	s := speaking()
	listen := func(id string) string { return said(id, "subscriptions/listen", `"notifications":{},`+envelope) }
	for i := range maximumSubscriptions {
		s.hear(listen(fmt.Sprint(i + 1)))
	}
	s.hear(listen("9999"))
	if got := s.sent[len(s.sent)-1]; !strings.Contains(got, "Subscription limit reached") {
		t.Fatal(got)
	}
	s.hear(said("", "notifications/cancelled", `"requestId":1,`+envelope))
	if len(s.cancelled) != 0 || len(s.subscriptions) != maximumSubscriptions-1 {
		t.Fatal(s.cancelled, len(s.subscriptions))
	}
	s.sent = nil
	s.end()
	s.end()
	if len(s.sent) != maximumSubscriptions-1 || !strings.Contains(s.sent[0], `"id":2,`) {
		t.Fatal(len(s.sent))
	}
}
