package registry

import (
	"fmt"
	"strings"
	"testing"
)

// owned is the task the owner's admission makes of candidate i.
func owned(i int) Task {
	return Task{
		ID: fmt.Sprintf("task-%d", i), SessionID: fmt.Sprintf("session-%d", i), TurnID: fmt.Sprintf("turn-%d", i),
		Label: fmt.Sprintf("ChatGPT task %d", i), RequestedModel: "Account default", RequestedMode: "Account default",
		Lifecycle: Idle,
	}
}

func summary(phase AgentPhase, delivery Delivery) AgentSummary {
	return AgentSummary{
		Presence: Reported, Binding: strings.Repeat("a", 64), Phase: phase, WorkspaceID: "workspace-a",
		Delivery: delivery, Enforcement: EnforcementVerified,
	}
}

var lifecycles = []Lifecycle{Idle, Running, Cancelled, Completed, Failed, Unknown}

func TestNormalizedRefusesAValueOutsideItsRule(t *testing.T) {
	agent := func(edit func(*AgentSummary)) func(*Task) {
		return func(task *Task) {
			task.Agent = summary(AgentRunning, DeliveryNone)
			edit(&task.Agent)
		}
	}
	context := func(edit func(*ContextSummary)) func(*Task) {
		return func(task *Task) {
			task.Context = ContextSummary{Presence: Reported, Epoch: 1, Phase: ContextActive}
			edit(&task.Context)
		}
	}
	long := strings.Repeat("x", 161)
	for name, edit := range map[string]func(*Task){
		"lifecycle":           func(task *Task) { task.Lifecycle = "event_driven" },
		"no lifecycle":        func(task *Task) { task.Lifecycle = "" },
		"label":               func(task *Task) { task.Label = long[:81] },
		"model":               func(task *Task) { task.RequestedModel = long[:121] },
		"mode":                func(task *Task) { task.ObservedMode = " " },
		"url":                 func(task *Task) { task.ConversationURL = "chatgpt.com" },
		"agent presence":      func(task *Task) { task.Agent.Presence = 3 },
		"absent agent fields": func(task *Task) { task.Agent.WorkspaceID = "w" },
		"agent phase":         agent(func(a *AgentSummary) { a.Phase = "idle" }),
		"agent workspace":     agent(func(a *AgentSummary) { a.WorkspaceID = long[:121] }),
		"agent delivery":      agent(func(a *AgentSummary) { a.Delivery = "" }),
		"agent enforcement":   agent(func(a *AgentSummary) { a.Enforcement = "" }),
		"agent observation":   agent(func(a *AgentSummary) { a.Observation = "stale" }),
		"agent binding":       agent(func(a *AgentSummary) { a.Binding = strings.Repeat("g", 64) }),
		"context presence":    func(task *Task) { task.Context.Presence = 3 },
		"absent context":      func(task *Task) { task.Context.Epoch = 1 },
		"context epoch":       context(func(c *ContextSummary) { c.Epoch = maxInteger + 1 }),
		"context phase":       context(func(c *ContextSummary) { c.Phase = "" }),
		"context source":      context(func(c *ContextSummary) { c.Source = "other" }),
		"context code":        context(func(c *ContextSummary) { c.Code = long }),
	} {
		task := owned(1)
		edit(&task)
		if _, err := task.normalized(); err != ErrValue {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNormalizedKeepsEveryLegalWord(t *testing.T) {
	task := owned(1)
	task.RequestedModel, task.ObservedModel, task.RequestedMode, task.ObservedMode = " a ", " b ", " c ", " d "
	for _, lifecycle := range lifecycles {
		task.Lifecycle = lifecycle
		for _, phase := range []AgentPhase{AgentRunning, AgentCompleted, AgentCancelled, AgentFailed, AgentUnknown} {
			task.Agent = summary(phase, DeliveryAcknowledged)
			task.Agent.Binding, task.Agent.Observation = "", ObservationUnavailable
			if got, err := task.normalized(); err != nil || got.Agent != task.Agent {
				t.Fatal(lifecycle, phase, err)
			}
		}
	}
	for _, phase := range []ContextStage{
		ContextActive, ContextQuiescing, ContextRequested, ContextValidated, ContextStored,
		ContextOffered, ContextConfirmed, ContextRetired, ContextBlocked, ContextUnconfirmed,
	} {
		task.Context = ContextSummary{Presence: Reported, Epoch: maxInteger, Phase: phase, Source: SourceAgent, Code: " kept "}
		got, err := task.normalized()
		if err != nil || got.Context != task.Context {
			t.Fatal(phase, err)
		}
		if got.RequestedModel != "a" || got.ObservedModel != "b" || got.RequestedMode != "c" || got.ObservedMode != "d" {
			t.Fatalf("%+v", got)
		}
	}
}

func TestAddressKeepsTheTextAndRefusesWhatNoBrowserParses(t *testing.T) {
	for value, want := range map[string]string{
		"":                             "",
		" https://chatgpt.com/c/a ":    "https://chatgpt.com/c/a",
		"https://chat\tgpt.com/\r\n":   "https://chatgpt.com/",
		"HTTPS://CHATGPT.COM:443/c/..": "HTTPS://CHATGPT.COM:443/c/..",
		"https://a.com/ b":             "https://a.com/ b",
		"http://a b@c.com":             "http://a b@c.com",
		"https:a.com":                  "https:a.com",
		"mailto:someone@example.com":   "mailto:someone@example.com",
		"about:blank":                  "about:blank",
		"a+b-c.1:":                     "a+b-c.1:",
		"file://":                      "file://",
		"\x01https://a.com":            "\x01https://a.com",
		"https:////x?y#z":              "https:////x?y#z",
		"https://user:pass@a.com:8/":   "https://user:pass@a.com:8/",
		"http://a.com:":                "http://a.com:",
		"http://a.com:000080":          "http://a.com:000080",
		"wss://a.com:65535":            "wss://a.com:65535",
		"http://[::1]":                 "http://[::1]",
		"http://[1:2::3]:80/x":         "http://[1:2::3]:80/x",
		"http://[::ffff:1.2.3.4]:":     "http://[::ffff:1.2.3.4]:",
		"http://%41.com":               "http://%41.com",
		"http://a_b-c~!$&'()*+,;=.com": "http://a_b-c~!$&'()*+,;=.com",
		"foo://a b:x[":                 "foo://a b:x[",
		// An IPv4 address in each of its spellings, and names that do not end in
		// a number, keep their text.
		"http://1.2.3.4.":                "http://1.2.3.4.",
		"http://0300.0X7f.1":             "http://0300.0X7f.1",
		"http://0x.0x.0":                 "http://0x.0x.0",
		"http://127.1:80":                "http://127.1:80",
		"http://4294967295":              "http://4294967295",
		"http://1.16777215":              "http://1.16777215",
		"http://1.2.65535":               "http://1.2.65535",
		"http://%31%2e1":                 "http://%31%2e1",
		"http://123.foo":                 "http://123.foo",
		"http://a.1x":                    "http://a.1x",
		"http://a.0x1g":                  "http://a.0x1g",
		"http://a.99999999999999999999z": "http://a.99999999999999999999z",
		"http://1..":                     "http://1..",
		"http://.":                       "http://.",
		// Not judged here: the address parser maps a name that is not ASCII first.
		"http://\uff11.1":     "http://\uff11.1",
		"http://a.com/\ufffd": "http://a.com/\ufffd",
		"foo://example.999":   "foo://example.999",
		// Halves that a tab kept apart are one character once it is taken out.
		"a:\xed\xa0\x80\t\xed\xb0\x80.": "a:\U00010000.",
	} {
		if got, ok := address(value); !ok || got != want {
			t.Errorf("%q: %q %v", value, got, ok)
		}
	}
	for _, value := range []string{
		" ", "/c/0123", "chatgpt.com", "1a:x", ":x", "a b:x", "https:", "http://", "https://:80", "https://user@",
		"https://chat gpt.com/", `ws:\\a b\c`, "ftp://?a", "https://\xff",
		"http://a.com:x", "http://a.com:8a", "http://a.com:-1", "HTTP://a.com:65536",
		"http://a.com:0000000000000000000065536", "http://a:1:2", "http://a<b", "http://a>b", "http://a^b",
		"http://a|b", "http://a[b", "http://a]b", "http://a%b", "http://a%2", "http://a%zz", "http://a%20b",
		"http://a%2fb", "http://a\x01b", "http://a\x7fb", "http://[::1", "http://[]", "http://[g::]",
		"http://[1.2.3.4]", "http://[1::2::3]", "http://[00001::]", "http://[::1.02.3.4]", "http://[fe80::1%eth0]",
		"http://[::1]x", "http://[::1]:x", "http://[::1]:65536",
		"https://example.999/", "http://a.0x1f", "http://a.0x", "http://foo.09", "http://09", "http://256.0.0.1",
		"http://1.256.1", "http://1.2.3.256", "http://1.2.65536", "http://1.16777216", "http://4294967296",
		"http://99999999999999999999999", "http://0xffffffffffffffffffff", "http://1.2.3.4.5", "http://1..2",
		"http://..1", "http://%61.%31", "http://xn--a.999",
		"http://ch\ufffdtgpt.com", "http://a%ef%bf%bd", "http://a%ff", "http://a%ed%a0%80", "http://ch\xed\xa0\x80tgpt.com",
		"a:\xed\xa0\x80\xed\xb0\x80", "a:\xc3\t\xa9",
	} {
		if got, ok := address(value); ok {
			t.Errorf("%q accepted as %q", value, got)
		}
	}
}

// Half a surrogate pair is storable and not portable in an identity; a label may
// keep it, as it is only shown.
func TestOnlyIdentitiesAndTheAddressHaveToBePortable(t *testing.T) {
	const half = "a\xed\xa0\x80"
	whole := owned(1)
	whole.Label = half
	whole.Agent = summary(AgentRunning, DeliveryNone)
	if _, err := whole.normalized(); err != nil || !whole.Portable() {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(*Task){
		"task":      func(t *Task) { t.ID = half },
		"session":   func(t *Task) { t.SessionID = half },
		"turn":      func(t *Task) { t.TurnID = half },
		"workspace": func(t *Task) { t.Agent.WorkspaceID = half },
		"address":   func(t *Task) { t.ConversationURL = "https://chatgpt.com/c/" + half },
	} {
		task := whole
		spoil(&task)
		if _, err := task.normalized(); err != nil || task.Portable() {
			t.Error(name, err)
		}
	}
}
