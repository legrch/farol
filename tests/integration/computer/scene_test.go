//go:build darwin || linux

package computer_test

import (
	"strings"
)

const (
	initialize  = `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"client","version":"1"}}}`
	initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	// envelope is what every request of protocol 2026-07-28 carries.
	envelope = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	discover = `{"jsonrpc":"2.0","id":"d","method":"server/discover","params":{` + envelope + `}}`
)

func ask(id, method, params string) string {
	if params != "" {
		params = `,"params":` + params
	}
	return `{"jsonrpc":"2.0","id":` + id + `,"method":"` + method + `"` + params + `}`
}

func read(id, text string) string {
	return ask(id, "tools/call", `{"name":"fixture_read","arguments":{"text":"`+text+`"}}`)
}

func effect(id, operation, text string) string {
	return ask(id, "tools/call", `{"name":"fixture_effect","arguments":{"operationId":"`+operation+`","text":"`+text+`"}}`)
}

func cancel(params string) string {
	return `{"jsonrpc":"2.0","method":"notifications/cancelled","params":` + params + `}`
}

// quiet is a line that no answer follows.
type quiet string

// each sends one line at a time and waits for its answer. It ends with a ping,
// whose answer shows that the quiet lines before it were taken too.
func each(name string, lines ...any) scene {
	s, answers := scene{name: name}, 0
	for _, line := range append(lines, ask(`"end"`, "ping", "")) {
		if text, ok := line.(quiet); ok {
			s.steps = append(s.steps, send(string(text)))
			continue
		}
		answers++
		s.steps = append(s.steps, send(line.(string)), answered(answers))
	}
	s.steps = append(s.steps, eof)
	return s
}

func scenes() []scene {
	start := func(params string) string { return ask("1", "initialize", params) }
	call := func(params string) string { return ask("1", "tools/call", params) }
	claim := func(id, method, rest string) string { return ask(id, method, `{`+rest+envelope+`}`) }
	meta := func(id, method, inner string) string { return ask(id, method, `{"_meta":{`+inner+`}}`) }
	const (
		version = `"io.modelcontextprotocol/protocolVersion":"2026-07-28"`
		able    = `"io.modelcontextprotocol/clientCapabilities":{}`
		client  = `"clientInfo":{"name":"c","version":"1"}`
	)
	big := strings.Repeat("x", 10<<20)
	return []scene{
		// The handshake and its older versions.
		each("handshake and list", initialize, quiet(initialized), ask("1", "tools/list", ""), ask("2", "tools/list", `{"cursor":"x"}`)),
		each("version 2025-06-18", strings.Replace(initialize, "2025-11-25", "2025-06-18", 1)),
		each("version 2025-03-26", strings.Replace(initialize, "2025-11-25", "2025-03-26", 1)),
		each("version 2024-11-05", strings.Replace(initialize, "2025-11-25", "2024-11-05", 1)),
		each("version 2024-10-07", strings.Replace(initialize, "2025-11-25", "2024-10-07", 1)),
		each("version never known", strings.Replace(initialize, "2025-11-25", "1999-01-01", 1)),
		each("version of the other era by initialize", strings.Replace(initialize, "2025-11-25", "2026-07-28", 1)),
		each("two handshakes", initialize, strings.Replace(initialize, "2025-11-25", "2025-03-26", 1)),
		each("no handshake", ask("1", "tools/list", ""), read("2", "a")),
		each("handshake with everything", start(`{"protocolVersion":"2025-11-25","capabilities":{"experimental":{"a":{"b":1}},"sampling":{"context":{},"tools":{}},"elicitation":{},"roots":{"listChanged":true},"tasks":{"list":{},"requests":{"sampling":{"createMessage":{}}}},"extensions":{"x":{}},"other":5},"clientInfo":{"name":"c","version":"1","title":"t","icons":[{"src":"s","mimeType":"m","sizes":["1x1"],"theme":"dark"}],"websiteUrl":"w","description":"d"},"more":1}`)),
		// Handshakes that are refused.
		each("handshake without params", ask("1", "initialize", "")),
		each("handshake with empty params", start(`{}`)),
		each("handshake with wrong types", start(`{"protocolVersion":5,"capabilities":[],"clientInfo":"x"}`)),
		each("handshake with wrong client", start(`{"protocolVersion":"2025-11-25","capabilities":null,"clientInfo":{"name":null,"version":true,"title":1.5,"icons":[{"src":1,"sizes":"x","theme":"blue"},3],"websiteUrl":{},"description":[]}}`)),
		each("handshake with wrong capabilities", start(`{"protocolVersion":"2025-11-25","capabilities":{"experimental":{"a":1,"b":"x"},"sampling":{"context":1,"tools":[]},"elicitation":{"form":5,"url":[]},"roots":{"listChanged":1},"tasks":{"list":1,"cancel":null,"requests":{"sampling":{"createMessage":1},"elicitation":{"create":"x"}}},"extensions":[]},`+client+`}`)),
		each("handshake with wrong capability kinds", start(`{"protocolVersion":"2025-11-25","capabilities":{"experimental":[],"sampling":1,"elicitation":7,"roots":null,"tasks":5,"extensions":{"a":[]}},`+client+`}`)),
		each("handshake with a wrong form", start(`{"protocolVersion":"2025-11-25","capabilities":{"elicitation":{"form":{"applyDefaults":1}}},`+client+`}`), start(`{"protocolVersion":"2025-11-25","capabilities":{"elicitation":[],"tasks":{"requests":{"sampling":1,"elicitation":[]}}},`+client+`}`)),
		// Requests that no method serves, and other messages.
		each("methods that are not served", initialize, ask("1", "nothing/here", ""), ask("2", "resources/list", ""), ask("3", "server/discover", ""), ask("4", "logging/setLevel", `{"level":"info"}`), ask("5", "", ""), ask("6", "subscriptions/listen", `{"notifications":{}}`)),
		each("other messages", initialize, quiet(`{"jsonrpc":"2.0","method":"notifications/unknown"}`), quiet(`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":1,"progress":1}}`),
			quiet(`{"jsonrpc":"2.0","method":"tools/list"}`), quiet(`{"jsonrpc":"2.0","id":5,"result":{}}`), quiet(`{"jsonrpc":"2.0","id":5,"error":{"code":1,"message":"x"}}`), quiet(`{"jsonrpc":"2.0","error":{"code":1,"message":"x"}}`)),
		each("a response before anything else", quiet(`{"jsonrpc":"2.0","id":5,"result":{}}`)),
		// Lines that are no message.
		each("no JSON", initialize, quiet(""), quiet("nonsense"), quiet(`{"jsonrpc":"2.0","id":1,"method":"ping"`), quiet("\ufeff"+ask("1", "ping", "")), quiet(" "), quiet("\r")),
		each("lines with a carriage return", initialize+"\r", ask("1", "ping", "")+"\r", "\t"+`{ "id" : 2 , "method" : "nothing" , "jsonrpc" : "2.0" }`+" "),
		each("a batch", initialize, quiet(`[`+ask("1", "ping", "")+`,`+ask("2", "ping", "")+`]`), quiet(`[]`)),
		each("JSON that is no message", initialize, quiet(`null`), quiet(`1`), quiet(`"x"`), quiet(`{}`), quiet(`{"jsonrpc":"1.0","id":1,"method":"ping"}`), quiet(`{"id":1,"method":"ping"}`), quiet(`{"jsonrpc":"2.0","id":1}`), quiet(`{"jsonrpc":"2.0","id":1,"method":5}`),
			quiet(`{"jsonrpc":"2.0","id":1,"method":"ping","extra":1}`), quiet(`{"jsonrpc":"2.0","id":1,"method":"ping","params":[]}`), quiet(`{"jsonrpc":"2.0","id":1,"method":"ping","params":null}`), quiet(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":5}}`),
			quiet(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"progressToken":1.5}}}`), quiet(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"io.modelcontextprotocol/related-task":{}}}}`),
			quiet(`{"jsonrpc":"2.0","id":1,"result":1}`), quiet(`{"jsonrpc":"2.0","id":1,"error":{"code":1.5,"message":"x"}}`), quiet(`{"jsonrpc":"2.0","id":1,"error":{"code":1}}`), quiet(`{"JSONRPC":"2.0","ID":1,"METHOD":"ping"}`)),
		each("bytes that are not UTF-8", ask("\"\xff \xe2\x82 \xed\xa0\x80 \xf0\x9f\x98 \xc0\xaf\"", "ping", "")),
		// Request IDs.
		each("ids", ask(`"a"`, "ping", ""), ask(`""`, "ping", ""), ask("-0", "ping", ""), ask("1.0", "ping", ""), ask("1e3", "ping", ""), ask("-5", "ping", ""), ask("9007199254740991", "ping", ""),
			ask(`"\u003c\u2028\u0001\b\f\n\r\t\u007f\"\\\/é😀"`, "ping", ""), ask(`"\ud800x\udc00"`, "ping", ""), ask("\"<&>\u2028\"", "ping", ""), `{"jsonrpc":"2.0","id":1,"id":2,"method":"ping"}`),
		each("ids that are none", initialize, quiet(ask("null", "ping", "")), quiet(ask("1.5", "ping", "")), quiet(ask("9007199254740992", "ping", "")), quiet(ask("true", "ping", "")), quiet(ask("[]", "ping", "")), quiet(ask("1e999", "ping", ""))),
		// Tool calls.
		each("answers", initialize, read("1", "a <b> & \u2028 é"), effect("2", "o1", "a"), read("3", "refused"), read("4", "unknown"), read("5", "unavailable"), read("6", "fault"), read("7", "stopping"),
			`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"fixture_read","arguments":{"text":"one"},"arguments":{"text":"two"}}}`),
		each("calls without a tool", initialize, call(`{"name":"nothing"}`), call(`{"name":"<é>\u2028","arguments":{}}`), call(`{"name":""}`), call(`{"name":"fixture_read","requestState":5}`)),
		each("calls with wrong arguments", initialize, call(`{"name":"fixture_read"}`), call(`{"name":"fixture_read","arguments":{}}`), call(`{"name":"fixture_read","arguments":{"text":5}}`),
			call(`{"name":"fixture_read","arguments":{"text":"a","more":1}}`), call(`{"name":"fixture_effect","arguments":{"text":"a"}}`)),
		each("calls with wrong params", initialize, ask("1", "tools/call", ""), call(`{}`), call(`{"name":5}`), call(`{"name":"fixture_read","arguments":[]}`), call(`{"name":"fixture_read","arguments":null}`), call(`{"name":"fixture_read","arguments":"x"}`),
			call(`{"arguments":5,"task":{"ttl":"x"}}`), call(`{"name":"fixture_read","task":5}`), ask("1", "tools/list", `{"cursor":5}`), ask("1", "tools/list", `{"cursor":null}`)),
		each("calls with what else a request may carry", initialize, call(`{"name":"fixture_read","arguments":{"text":"a"},"task":{"ttl":1,"x":2},"other":1,"requestState":"s","inputResponses":5,"_meta":{"progressToken":"p","x":1}}`),
			ask("2", "tools/list", `{"_meta":{"progressToken":1,"io.modelcontextprotocol/related-task":{"taskId":"t"}},"more":1}`)),
		each("calls that are wrong twice", initialize, call(`{"name":5,"requestState":5}`), call(`{"name":"nothing","requestState":5}`), call(`{"name":"fixture_read","arguments":{},"requestState":null}`), ask("1", "tools/list", `{"requestState":5}`)),
		// The era of 2026-07-28.
		each("discover and call", discover, claim("1", "tools/list", ""), claim("2", "tools/call", `"name":"fixture_read","arguments":{"text":"a"},`), claim("3", "tools/call", `"name":"fixture_read","arguments":{"text":"refused"},`)),
		each("discover twice, then the older era", discover, discover, initialize, ask("1", "tools/list", ""), discover),
		each("the newer era without discover", claim("1", "tools/list", `"cursor":"x",`), claim("2", "ping", ""), claim("3", "nothing", ""), discover, initialize, claim("4", "resources/list", "")),
		each("the newer era and its envelope", discover, claim("0", "tools/list", ""), ask("1", "tools/list", ""), ask("2", "tools/list", `{}`), meta("3", "tools/list", version), meta("4", "tools/list", `"io.modelcontextprotocol/protocolVersion":5,`+able),
			meta("5", "tools/list", version+`,"io.modelcontextprotocol/clientCapabilities":{"roots":5},"io.modelcontextprotocol/clientInfo":{"name":1},"io.modelcontextprotocol/logLevel":"x"`), meta("6", "tools/list", `"io.modelcontextprotocol/protocolVersion":"2030-01-01",`+able), claim("7", "initialize", ``)),
		each("an envelope that is wrong at first", meta("1", "tools/list", version), meta("2", "tools/list", `"io.modelcontextprotocol/protocolVersion":5`), meta("3", "tools/list", `"io.modelcontextprotocol/protocolVersion":"2030-01-01",`+able), meta("4", "initialize", version),
			meta("5", "tools/list", version+`,"io.modelcontextprotocol/clientCapabilities":{"roots":5},"io.modelcontextprotocol/clientInfo":{"name":1},"io.modelcontextprotocol/logLevel":"x"`),
			quiet(`{"jsonrpc":"2.0","method":"notifications/x","params":{"_meta":{`+version+`}}}`), quiet(`{"jsonrpc":"2.0","method":"notifications/x","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2030-01-01",`+able+`}}}`), ask("6", "ping", "")),
		each("the newer era and wrong calls", claim("1", "tools/call", ""), claim("2", "tools/call", `"name":"nothing",`), claim("3", "tools/call", `"name":"fixture_read","arguments":{},`), claim("4", "tools/call", `"name":"fixture_read","arguments":[],"inputResponses":5,"requestState":"x",`),
			claim("5", "tools/call", `"name":"fixture_read","requestState":5,`), claim("6", "tools/list", `"cursor":5,`), claim("7", "initialize", `"protocolVersion":"2025-11-25",`), ask("8", "initialize", `{}`)),
		each("subscriptions", claim("1", "subscriptions/listen", `"notifications":{"toolsListChanged":true,"promptsListChanged":true,"resourceSubscriptions":["a"]},`), claim(`"s"`, "subscriptions/listen", `"notifications":{},`), claim("3", "subscriptions/listen", ""),
			claim("4", "subscriptions/listen", `"notifications":{"toolsListChanged":5},`), ask("5", "subscriptions/listen", `{"notifications":{}}`), quiet(cancel(`{"requestId":1}`)), claim("6", "subscriptions/listen", `"notifications":{"toolsListChanged":false},`), claim("7", "subscriptions/listen", `"notifications":{"toolsListChanged":true},`)),
		// Lines past the bound.
		each("a line too long", initialize, ask("1", "ping", `{"x":"`+big+`"}`), ask("2", "ping", ""), `{"method":"ping","params":{"id":7,"x":"`+big+`"},"jsonrpc":"2.0","id":"<3>"}`, ask("4", "ping", `{"x":"`+big[:10<<20-61]+`"}`)),
		{
			name:       "a line too long without an id",
			concurrent: true,
			steps:      []step{send(initialize, `{"jsonrpc":"2.0","method":"x","params":{"x":"`+big+`"}}`)},
		},
		{
			name:       "a line too long that is broken",
			concurrent: true,
			steps:      []step{send(initialize, `{"jsonrpc":"2.0","id":1,"id"x:"`+big+`"}`)},
		},
		// Cancellation.
		{
			name:       "cancel before dispatch",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "a"), cancel(`{"requestId":1}`), ask("3", "ping", "")), answered(2), eof},
		},
		{
			name:       "cancel after dispatch",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold a"), effect("2", "o2", "hold b")), asked(2), send(cancel(`{"requestId":1,"reason":"x"}`), cancel(`{"requestId":"2"}`), cancel(`{"requestId":2,"reason":5}`), cancel(`{"requestId":null}`), cancel(`{}`), cancel(`{"requestId":9}`), ask("3", "ping", "")), answered(2), release, answered(3), eof},
		},
		{
			name:       "cancel a read after dispatch",
			concurrent: true,
			steps:      []step{send(initialize, read("1", "hold a")), asked(1), send(cancel(`{"requestId":1.0}`), ask("3", "ping", "")), answered(2), release, eof},
		},
		{
			name:       "cancel an id that cannot be cancelled",
			concurrent: true,
			steps:      []step{send(initialize, read("0", "hold a"), read(`""`, "hold b")), asked(2), send(cancel(`{"requestId":0}`), cancel(`{"requestId":""}`), ask("3", "ping", "")), answered(2), release, answered(4), eof},
		},
		{
			name:       "an id used twice",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold a")), asked(1), send(effect("1", "o2", "hold b")), asked(2), send(cancel(`{"requestId":1}`), ask("3", "ping", "")), answered(2), release, answered(3), eof},
		},
		{
			name:       "an operation sent twice",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold a")), asked(1), send(effect("2", "o1", "b")), answered(2), release, answered(3), send(effect("3", "o1", "refused")), answered(4), send(effect("4", "o9", "refused")), answered(5), send(effect("5", "o9", "refused")), answered(6), eof},
		},
		// The end.
		{name: "end before anything", concurrent: true, steps: []step{eof}},
		{
			name:       "a partial line at the end",
			concurrent: true,
			steps:      []step{send(initialize), answered(1), raw(ask("1", "ping", "")), eof},
		},
		{
			name:       "everything at once",
			concurrent: true,
			steps:      []step{send(initialize, read("1", "a"), effect("2", "o1", "b"), ask("3", "tools/list", "")), eof},
		},
		{
			name:       "end with a call that ends in time",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold a")), asked(1), eof, release},
		},
		{
			name:       "end with a call that does not",
			concurrent: true,
			steps:      []step{send(initialize, read("1", "hold a")), asked(1), eof, answered(2), release},
		},
		{
			name:       "end with an effect that does not",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold a")), asked(1), eof, answered(2), release},
		},
		{
			name:       "end with a call that never ends",
			concurrent: true,
			steps:      []step{send(initialize, read("1", "hold a")), asked(1), eof},
		},
		{
			name:       "end after an effect of unknown outcome",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "unknown")), answered(2), eof},
		},
		{
			name:       "end after an effect that is not settled",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "phase")), answered(2), eof},
		},
		{
			name:       "end after a read of unknown outcome",
			concurrent: true,
			steps:      []step{send(initialize, read("1", "unknown")), answered(2), eof},
		},
		{name: "a signal with nothing under way", concurrent: true, steps: []step{send(initialize), answered(1), term}},
		{
			name:       "a signal with an effect under way",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold a")), asked(1), term, answered(2), release},
		},
		{name: "a signal before the join", concurrent: true, unjoined: true, steps: []step{joining, term}},
		{
			name:       "a signal after the end",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold a")), asked(1), eof, term, release},
		},
		{
			name:       "a second signal",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold a")), asked(1), term, stopped, term},
		},
		{
			name:       "a call after a signal",
			concurrent: true,
			steps:      []step{send(initialize, read("1", "hold a")), asked(1), term, stopped, send(read("2", "b"), effect("3", "o1", "c"), ask("4", "ping", "")), answered(4), release},
		},
		{name: "a Stop with nothing under way", concurrent: true, steps: []step{send(initialize), answered(1), stop}},
		{
			name:       "a Stop with calls under way",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold a"), read("2", "hold b")), asked(2), stop, stopped, release},
		},
		{
			name:       "a Stop that the engine names",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold stopping")), asked(1), stop, stopped, release},
		},
		{
			name:       "a client that takes no answers",
			concurrent: true,
			steps:      []step{send(initialize), answered(1), deaf, troubled, send(effect("2", "o1", "a")), eof},
		},
		{name: "a leave refused as busy twice", concurrent: true, steps: []step{busy, send(initialize), answered(1), eof}},
		{
			name:       "a frame of the engine that is too large",
			concurrent: true,
			steps:      []step{send(initialize, read("1", "oversized")), answered(2)},
		},
		{
			name:       "the engine leaves with nothing under way",
			concurrent: true,
			steps:      []step{send(initialize), answered(1), drop},
		},
		{
			name:       "the engine leaves with calls under way",
			concurrent: true,
			steps:      []step{send(initialize, effect("1", "o1", "hold a"), read("2", "hold b")), asked(2), drop},
		},
		{
			name:       "the end with subscriptions",
			concurrent: true,
			steps:      []step{send(claim("1", "subscriptions/listen", `"notifications":{"toolsListChanged":true},`), claim(`"s"`, "subscriptions/listen", `"notifications":{},`)), answered(2), eof},
		},
	}
}
