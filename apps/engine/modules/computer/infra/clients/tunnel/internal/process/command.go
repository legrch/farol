//go:build unix

// Package process runs what the connector starts: the one-shot commands of the
// client and the anchor of its tunnel, with the line the anchor reports.
package process

import (
	"bytes"
	"os"
	"time"
)

// Command is one execution of the tunnel-client with its closed environment.
type Command struct {
	Path        string
	Arguments   []string
	Directory   string
	Environment []string
	Timeout     time.Duration
	// stdout and stderr, when set, keep what the command said.
	Stdout *bytes.Buffer
	Stderr *bytes.Buffer
	// lock, set for the tunnel only, is the taken lock the client inherits.
	Lock *os.File
}
