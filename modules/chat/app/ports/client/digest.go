package client

// IntentDigester returns lowercase SHA-256 of the complete canonical input.
// App prepares the bytes; concrete hashing stays injected. Hashing performs no
// provider/native IO. A digest includes identity, target, selection and prompt.
type IntentDigester interface{ Digest([]byte) (string, error) }
