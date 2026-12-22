package client

// CallEntropy draws what makes a tool call ID unguessable: 16 lowercase
// hexadecimal characters of fresh randomness.
type CallEntropy interface{ Draw() (string, error) }
