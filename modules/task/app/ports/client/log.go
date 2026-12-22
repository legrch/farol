package client

// Log takes one content-free line about a failure that changes no answer.
type Log interface{ Println(values ...any) }
