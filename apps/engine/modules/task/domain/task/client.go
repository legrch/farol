package task

// Client identifies the connector chosen by the trusted session owner.
type Client string

const (
	ChatGPT     Client = "chatgpt"
	ClaudeLocal Client = "claude-local"
)

func (c Client) Valid() bool {
	return c == ChatGPT || c == ClaudeLocal
}

// Stored keeps the original journal bytes for ChatGPT.
func (c Client) Stored() string {
	if c == ChatGPT {
		return ""
	}
	return string(c)
}

// StoredClient reads the optional client of an admission.
func StoredClient(text string) (Client, bool) {
	if text == "" {
		return ChatGPT, true
	}
	client := Client(text)
	return client, client == ClaudeLocal
}

// Owns compares a connector with the client that started the task.
func (c Client) Owns(binding AdmissionBinding) bool {
	client, valid := StoredClient(binding.Client)
	return valid && client == c
}
