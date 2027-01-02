package identity

// Client identifies the connector chosen by the trusted session owner.
type Client string

const (
	ChatGPT     Client = "chatgpt"
	ClaudeLocal Client = "claude-local"
)

// Valid reports whether the trusted host names a supported client.
func (c Client) Valid() bool {
	return c == ChatGPT || c == ClaudeLocal
}

// Stored omits the original client so its records keep their canonical bytes.
func (c Client) Stored() string {
	if c == ChatGPT {
		return ""
	}
	return string(c)
}

// StoredClient reads the optional client of an existing operation.
func StoredClient(text string) (Client, bool) {
	if text == "" {
		return ChatGPT, true
	}
	c := Client(text)
	return c, c == ClaudeLocal
}
