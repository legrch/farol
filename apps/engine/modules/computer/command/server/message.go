package server

import (
	"encoding/json"
	"unicode/utf8"

	"golang.org/x/text/encoding/unicode"
)

const (
	prefix          = "io.modelcontextprotocol/"
	keyVersion      = prefix + "protocolVersion"
	keyClient       = prefix + "clientInfo"
	keyCapabilities = prefix + "clientCapabilities"
	keyLogLevel     = prefix + "logLevel"
	keyServer       = prefix + "serverInfo"
	keySubscription = prefix + "subscriptionId"
)

type kind int

const (
	// nothing is a line that is not JSON: it is passed over in silence.
	nothing kind = iota
	// foreign is JSON that is no message of the protocol.
	foreign
	request
	notification
	response
)

// message is one JSON-RPC message of a client.
type message struct {
	kind   kind
	id     string // as identity spells it
	method string
	raw    json.RawMessage // the params, nil when absent
	params object
	meta   object // the _meta of the params, nil when absent
}

// read takes one line. A batch is no message.
func read(line []byte) message {
	// Bytes that are not UTF-8 become replacement characters, as in Node.
	if !utf8.Valid(line) {
		line, _ = unicode.UTF8.NewDecoder().Bytes(line)
	}
	var value json.RawMessage
	if json.Unmarshal(line, &value) != nil {
		return message{}
	}
	outer, ok := members(value)
	if version, is := text(outer["jsonrpc"]); !ok || !is || version != "2.0" {
		return message{kind: foreign}
	}
	delete(outer, "jsonrpc")
	m := message{kind: foreign}
	id, identified := outer["id"]
	if identified {
		if m.id, ok = identity(id); !ok {
			return m
		}
		delete(outer, "id")
	}
	if method, ok := text(outer["method"]); ok {
		m.method, m.raw = method, outer["params"]
		_, present := outer["params"]
		m.params, ok = members(m.raw)
		m.meta, _ = members(m.params["_meta"])
		delete(outer, "method")
		delete(outer, "params")
		switch {
		case len(outer) != 0, present && (!ok || !sound(m.params)):
		case identified:
			m.kind = request
		default:
			m.kind = notification
		}
		return m
	}
	result, answered := members(outer["result"])
	failed, refused := members(outer["error"])
	if len(outer) == 1 && (answered && identified && sound(result) || refused && fault(failed)) {
		m.kind = response
	}
	return m
}

// sound reports params, or a result, whose _meta may be read.
func sound(params object) bool {
	raw, present := params["_meta"]
	if !present {
		return true
	}
	meta, ok := members(raw)
	if !ok {
		return false
	}
	if token, present := meta["progressToken"]; present {
		if _, ok := identity(token); !ok {
			return false
		}
	}
	if raw, present := meta[prefix+"related-task"]; present {
		task, _ := members(raw)
		if _, ok := text(task["taskId"]); !ok {
			return false
		}
	}
	return true
}

func fault(failed object) bool {
	_, coded := integer(failed["code"])
	_, worded := text(failed["message"])
	return coded && worded
}
