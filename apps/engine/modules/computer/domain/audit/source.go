package audit

import "github.com/legrch/farol/apps/engine/modules/computer/domain/identity"

// Source is the name a connector client has in the operations log.
type Source string

// Only these two sources identify a connector.
const (
	ChatGPT Source = "ChatGPT"
	Claude  Source = "Claude"
)

// SourceOf accepts only the client selected by the session owner.
func SourceOf(c identity.Client) Source {
	switch c {
	case identity.ChatGPT:
		return ChatGPT
	case identity.ClaudeLocal:
		return Claude
	}
	return ""
}

// ModelID is the model of the connector's shell invocation.
func (s Source) ModelID() string {
	switch s {
	case ChatGPT:
		return "chatgpt"
	case Claude:
		return "claude"
	}
	return ""
}
