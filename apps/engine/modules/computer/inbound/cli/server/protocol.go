package server

import (
	"slices"
	"strings"
)

const (
	currentVersion = "2026-07-28"
	// serverInfo is the name and version every client was always told.
	serverInfo   = `{"name":"farol-computer","version":"0.1.0-preview.0"}`
	capabilities = `{"tools":{"listChanged":true}}`

	invalidRequest     = -32600
	methodNotFound     = -32601
	invalidParams      = -32602
	internalError      = -32603
	unsupportedVersion = -32022

	maximumSubscriptions = 1024
)

// era is what the first message settles: a client of the handshake, whose
// versions are older, or one that says the protocol with every request.
type era int

const (
	opening era = iota
	older
	newer
)

// protocol answers the messages of one client. It is not safe for concurrent
// use. It writes nothing itself and starts no call.
type protocol struct {
	schemas schemas
	// listed is the result of tools/list.
	listed string

	send func(line string, lost func())
	// trouble says that a message could not be taken.
	trouble func()
	// call starts a tool; cancel withdraws the latest request of an ID.
	call   func(id, name string, arguments []byte, current bool)
	cancel func(id string)

	era era
	// probed says that a client asked what the server speaks before it chose.
	probed        bool
	subscriptions []string
}

func versions() []string {
	return []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05", "2024-10-07"}
}

func (p *protocol) take(m message) {
	switch {
	case m.kind == nothing:
	case m.kind == foreign:
		p.trouble()
	case p.era == opening:
		p.open(m)
	case p.era == newer:
		p.takeNewer(m)
	default:
		p.deliver(m)
	}
}

// open settles the era by the first message that says one.
func (p *protocol) open(m message) {
	if m.kind == response {
		p.trouble()
		return
	}
	issues := p.envelopeIssues(m)
	version, versioned := text(m.meta[keyVersion])
	switch {
	case !m.claims(), m.method == "initialize" && !(versioned && version >= currentVersion && len(issues) == 0):
		p.era = older
		p.deliver(m)
	case len(issues) > 0:
		if m.kind != request {
			p.trouble()
			return
		}
		key, problem := string(quote(nil, issues[0].key)), string(quote(nil, issues[0].problem))
		p.fail(m.id, invalidParams, "Invalid _meta envelope for protocol revision "+currentVersion+": "+issues[0].key+": "+issues[0].problem,
			`{"envelope":{"key":`+key+`,"problem":`+problem+`}}`, nil)
	case version != currentVersion:
		p.trouble()
		if m.kind == request {
			p.unsupported(m.id, version, true)
		}
	case m.kind == request && m.method == "server/discover":
		p.probed = true
		p.deliver(m)
	case m.kind == notification && p.probed:
		p.deliver(m)
	default:
		p.era = newer
		p.takeNewer(m)
	}
}

func (p *protocol) takeNewer(m message) {
	version, versioned := text(m.meta[keyVersion])
	switch {
	case m.kind == request && m.method == "initialize" && !(versioned && version >= currentVersion && len(p.envelopeIssues(m)) == 0):
		p.trouble()
		requested, named := text(m.params["protocolVersion"])
		p.unsupported(m.id, requested, named)
	case m.kind == request && m.method == "subscriptions/listen":
		p.subscribe(m)
	case m.kind == notification && m.method == "notifications/cancelled" && p.unsubscribe(m):
	default:
		p.deliver(m)
	}
}

func (p *protocol) deliver(m message) {
	current := p.era != older
	switch m.kind {
	case notification:
		p.withdraw(m)
		return
	case response:
		return
	}
	switch {
	case !current && m.method == "initialize":
		p.initialize(m)
		return
	case !current && m.method == "ping":
		p.result(m.id, `{}`, nil)
		return
	case m.method == "tools/list", m.method == "tools/call", current && m.method == "server/discover":
	default:
		p.fail(m.id, methodNotFound, "Method not found", "", nil)
		return
	}
	if current {
		if problem := p.unenveloped(m); problem != "" {
			p.fail(m.id, invalidParams, problem, "", nil)
			return
		}
	}
	switch m.method {
	case "server/discover":
		p.result(m.id, `{"supportedVersions":["`+currentVersion+`"],"capabilities":`+capabilities+stamp(true)+`}`, nil)
	case "tools/list":
		if len(m.raw) != 0 {
			if issues := p.schemas.list(m.raw, []string{`"params"`}); len(issues) > 0 {
				p.fail(m.id, internalError, spelled(issues), "", nil)
				return
			}
		}
		listed := p.listed
		if current {
			listed = stamped(listed, true)
		}
		p.result(m.id, listed, nil)
	case "tools/call":
		p.callTool(m, current)
	}
}

// stamp is what every result of the newer era ends with.
func stamp(cached bool) string {
	cache := ""
	if cached {
		cache = `,"ttlMs":0,"cacheScope":"private"`
	}
	return `,"resultType":"complete"` + cache + `,"_meta":{"` + keyServer + `":` + serverInfo + `}`
}

// stamped is a result object with that end.
func stamped(result string, cached bool) string {
	return strings.TrimSuffix(result, "}") + stamp(cached) + "}"
}

func (p *protocol) initialize(m message) {
	if issues := p.schemas.initialize(m.raw, []string{`"params"`}); len(issues) > 0 {
		p.fail(m.id, internalError, spelled(issues), "", nil)
		return
	}
	version, _ := text(m.params["protocolVersion"])
	if known := versions(); !slices.Contains(known, version) {
		version = known[0]
	}
	p.result(m.id, `{"protocolVersion":"`+version+`","capabilities":`+capabilities+`,"serverInfo":`+serverInfo+`}`, nil)
}

func (p *protocol) callTool(m message, current bool) {
	check := p.schemas.call
	if current {
		check = p.schemas.current
	}
	if issues := check(m.raw, []string{`"params"`}); len(issues) > 0 {
		p.fail(m.id, invalidParams, "Invalid tools/call request: "+spelled(issues), "", nil)
		return
	}
	if state, present := m.params["requestState"]; present && kindOf(state) != "string" {
		p.fail(m.id, invalidParams, "Invalid or expired requestState", `{"reason":"invalid_request_state"}`, nil)
		return
	}
	name, _ := text(m.params["name"])
	p.call(m.id, name, m.params["arguments"], current)
}

// withdraw cancels the request a notification names. JavaScript takes 0 and ""
// for no ID.
func (p *protocol) withdraw(m message) {
	id, ok := identity(m.params["requestId"])
	if m.method != "notifications/cancelled" || !ok || id == "0" || id == `""` {
		return
	}
	if reason, present := m.params["reason"]; present && kindOf(reason) != "string" {
		return
	}
	p.cancel(id)
}

// claims reports a message that names its protocol version itself.
func (m message) claims() bool {
	_, claimed := m.meta[keyVersion]
	return claimed
}

type envelopeIssue struct {
	key     string
	problem string
}

// envelopeIssues are the missing keys, then what is wrong inside the others.
func (p *protocol) envelopeIssues(m message) (issues []envelopeIssue) {
	missing := map[string]bool{}
	for _, key := range []string{keyVersion, keyCapabilities} {
		if _, present := m.meta[key]; !present {
			missing[key] = true
			issues = append(issues, envelopeIssue{key, "missing"})
		}
	}
	for _, one := range p.schemas.envelope(m.params["_meta"], nil) {
		steps := make([]string, len(one.path))
		for i, step := range one.path {
			if steps[i] = step; step[0] == '"' {
				steps[i], _ = text([]byte(step))
			}
		}
		key := strings.Join(steps, ".")
		if len(steps) != 1 || !missing[key] {
			issues = append(issues, envelopeIssue{key, one.message})
		}
	}
	return issues
}

// unenveloped says what is wrong with the envelope of a request of the newer
// era, empty where nothing is.
func (p *protocol) unenveloped(m message) string {
	carried := slices.ContainsFunc([]string{keyVersion, keyClient, keyCapabilities, keyLogLevel}, func(key string) bool {
		_, present := m.meta[key]
		return present
	})
	if !carried {
		return "Request is missing the required _meta envelope for protocol revision " + currentVersion + " (" + keyVersion + ", " + keyCapabilities + ")"
	}
	var problems []string
	for _, one := range p.schemas.envelope(m.params["_meta"], nil) {
		problems = append(problems, one.message)
	}
	if len(problems) == 0 {
		return ""
	}
	return "Invalid _meta envelope for protocol revision " + currentVersion + ": " + strings.Join(problems, "; ")
}

// subscribe acknowledges a listener. The tools of a connection never change, so
// it is told nothing until the end.
func (p *protocol) subscribe(m message) {
	issues := []envelopeIssue{{"_meta", "the per-request envelope is required on protocol revision " + currentVersion}}
	if m.claims() {
		issues = p.envelopeIssues(m)
	}
	version, _ := text(m.meta[keyVersion])
	switch {
	case len(issues) > 0:
		p.fail(m.id, invalidParams, "Invalid _meta envelope: "+issues[0].key+": "+issues[0].problem, "", nil)
		return
	case version != currentVersion:
		p.unsupported(m.id, version, true)
		return
	case len(p.subscriptions) >= maximumSubscriptions:
		p.fail(m.id, internalError, "Subscription limit reached", "", nil)
		return
	case len(p.schemas.filter(m.params["notifications"], nil)) > 0:
		p.fail(m.id, invalidParams, "Invalid params: 'notifications' is required and must be a valid SubscriptionFilter", "", nil)
		return
	}
	filter, _ := members(m.params["notifications"])
	honored := `{}`
	if string(filter["toolsListChanged"]) == "true" {
		honored = `{"toolsListChanged":true}`
	}
	if !slices.Contains(p.subscriptions, m.id) {
		p.subscriptions = append(p.subscriptions, m.id)
	}
	p.send(`{"jsonrpc":"2.0","method":"notifications/subscriptions/acknowledged","params":{"notifications":`+honored+`,"_meta":{"`+keySubscription+`":`+m.id+`}}}`, nil)
}

func (p *protocol) unsubscribe(m message) bool {
	id, _ := identity(m.params["requestId"])
	at := slices.Index(p.subscriptions, id)
	if at < 0 {
		return false
	}
	p.subscriptions = slices.Delete(p.subscriptions, at, at+1)
	return true
}

// end answers every listener that is left.
func (p *protocol) end() {
	for _, id := range p.subscriptions {
		p.send(`{"jsonrpc":"2.0","id":`+id+`,"result":{"resultType":"complete","_meta":{"`+keySubscription+`":`+id+`,"`+keyServer+`":`+serverInfo+`}}}`, nil)
	}
	p.subscriptions = nil
}

func (p *protocol) result(id, body string, lost func()) {
	p.send(`{"result":`+body+`,"jsonrpc":"2.0","id":`+id+`}`, lost)
}

func (p *protocol) fail(id string, code int, words, data string, lost func()) {
	p.send(failed(id, code, words, data), lost)
}

func (p *protocol) unsupported(id, requested string, named bool) {
	words, data := "Unsupported protocol version: the request did not name a protocol version", `{"supported":["`+currentVersion+`"]`
	if named {
		words = "Unsupported protocol version: " + requested
		data += `,"requested":` + string(quote(nil, requested))
	}
	p.fail(id, unsupportedVersion, words, data+"}", nil)
}
