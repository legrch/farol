package turn

import "slices"

// Issue answers a tool call of the page.
type Issue struct {
	CallID string
	Code   Code
}

// Echo is one replayed item of a continuation: the digest of a call as issued,
// or of an output.
type Echo struct {
	ID, Digest string
	// Unreadable: an output that is no bounded text.
	Unreadable bool
}

// Replay is what a continuation request sends back.
type Replay struct {
	Key, Binding string
	// Unreadable: the input is no list of items.
	Unreadable     bool
	Calls, Outputs []Echo
}

// Reply answers a continuation. A refusal carries the word the host reads in
// Code and why in Reason, and leaves the call pending. Settlement is set when the
// page had already ended: the host now hears how. Round names the response of an
// accepted continuation.
type Reply struct {
	CallID       string
	Round        RoundID
	Code, Reason Code
	Settlement   Settlement
}

// Call issues the next tool call of a turn. One call is pending at a time.
// entropy is 16 lowercase hexadecimal characters; digest covers the call as the
// host will have to send it back.
func (r Route) Call(id ID, entropy, digest string) (Route, Issue) {
	e := r.turns[id]
	if e.broken {
		return r, Issue{Code: StreamInvalid}
	}
	if r.drained || e.stage != started || !e.open || e.pending ||
		len(entropy) != 16 || !hexadecimal(entropy) || !sha256(digest) {
		return r, Issue{Code: CallState}
	}
	issued := callPrefix + e.key[:16] + entropy
	if slices.ContainsFunc(e.calls, func(c call) bool { return c.id == issued }) {
		return r, Issue{Code: CallState}
	}
	next := r.clone()
	e.calls = append(slices.Clip(e.calls), call{id: issued, digest: digest})
	e.pending = true
	next.turns[id] = e
	return next, Issue{CallID: issued}
}

// Output accepts the output of the pending call, once, when the request replays
// every issued call and every earlier output unchanged.
func (r Route) Output(id ID, replay Replay) (Route, Reply) {
	e := r.turns[id]
	output, reason := e.accept(replay)
	if reason != "" {
		return r, Reply{Code: ContinuationInvalid, Reason: reason}
	}
	next := r.clone()
	last := len(e.calls) - 1
	e.calls = slices.Clone(e.calls)
	e.calls[last].output, e.pending = output, false
	e.round = RoundID(next.number())
	reply := Reply{CallID: e.calls[last].id, Round: e.round}
	if e.stage == returned {
		reply.Settlement = Settlement{Host: e.verdict, Code: e.code}
		e.open = false
	}
	next.put(id, e)
	return next, reply
}

// accept returns the digest of the pending call's output, or why the replay is
// refused. The order of the checks decides which reason the host is told.
func (e entry) accept(replay Replay) (string, Code) {
	if !e.open || e.stage < started || !e.pending {
		return "", OutputState
	}
	switch {
	case replay.Key != e.key:
		return "", OutputIdentity
	case replay.Binding != e.binding:
		return "", OutputBinding
	case replay.Unreadable:
		return "", OutputInput
	}
	calls, callsOnce := echoes(replay.Calls, e.key[:16])
	outputs, outputsOnce := echoes(replay.Outputs, e.key[:16])
	if !callsOnce || !outputsOnce || len(calls) != len(e.calls) || len(outputs) != len(e.calls) {
		return "", OutputCardinality
	}
	pending := ""
	for n, issued := range e.calls {
		sent, found := calls[issued.id]
		output, answered := outputs[issued.id]
		switch {
		case !found || !answered || sent.Digest != issued.digest:
			return "", OutputCall
		case output.Unreadable || !sha256(output.Digest):
			return "", OutputValue
		case n == len(e.calls)-1:
			pending = output.Digest
		case output.Digest != issued.output:
			return "", OutputReplay
		}
	}
	return pending, ""
}

// echoes indexes the replayed items of this turn's calls; other items are the
// host's own history. false means one call was replayed twice.
func echoes(items []Echo, tag string) (map[string]Echo, bool) {
	found := map[string]Echo{}
	for _, item := range items {
		if !issuedAs(item.ID, tag) {
			continue
		}
		if _, twice := found[item.ID]; twice {
			return nil, false
		}
		found[item.ID] = item
	}
	return found, true
}
