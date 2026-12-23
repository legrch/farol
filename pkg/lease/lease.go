// Package lease holds the product's promotion lease: a kernel lock on the one
// file <state directory>/promotion.lease, which apps/desktop/update/lease.ts
// takes too, with the same record in it. A holder excludes every other one, in
// this process or another, and a holder that dies loses the lock. A module
// publishes it as its own port in its infra.
package lease

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

var (
	ErrInvalid     = errors.New("lease request is not valid")
	ErrUnsafe      = errors.New("lease file is not private")
	ErrUnavailable = errors.New("lease cannot be used")
	ErrLost        = errors.New("lease is no longer the one held")
)

const (
	fileName = "promotion.lease"
	// A lock that was just released can still look taken while a child that its
	// holder is starting keeps a copy of the descriptor: up to 35 ms, measured.
	// A tenth of a second of short attempts passes that, and a real holder is
	// still answered busy soon.
	attempts        = 21
	pause           = 5 * time.Millisecond
	generationLimit = 200
)

// Lease takes the lock for one generation in one role. Constructing it touches
// nothing.
type Lease struct {
	path, generation, role string
	wait                   func(<-chan struct{}, time.Duration)
	write                  func(*os.File, []byte) error
}

// New takes the state directory that holds the lease file. The generation is
// the build that holds it, and the role is admission or promotion.
func New(directory, generation, role string) (*Lease, error) {
	// The record is compared byte for byte with the TypeScript one, and Go
	// alone escapes the two line separators.
	if !filepath.IsAbs(directory) || (role != "admission" && role != "promotion") || !utf8.ValidString(generation) ||
		strings.ContainsAny(generation, "\u2028\u2029") {
		return nil, ErrInvalid
	}
	if units := len(utf16.Encode([]rune(generation))); units < 1 || units > generationLimit {
		return nil, ErrInvalid
	}
	return &Lease{
		path: filepath.Join(directory, fileName), generation: generation, role: role,
		wait: sleep, write: record,
	}, nil
}

func sleep(done <-chan struct{}, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// record replaces the file's text and makes it durable. The text is for a
// person reading the state directory and is never the exclusion.
func record(f *os.File, text []byte) error {
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.WriteAt(text, 0); err != nil {
		return err
	}
	return f.Sync()
}

func (l *Lease) describe(at time.Time) ([]byte, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(struct {
		Schema     int    `json:"schema"`
		Generation string `json:"generation"`
		Role       string `json:"role"`
		PID        int    `json:"pid"`
		Nonce      string `json:"nonce"`
		AcquiredAt string `json:"acquiredAt"`
	}{1, l.generation, l.role, os.Getpid(), hex.EncodeToString(nonce[:]), at.UTC().Format("2006-01-02T15:04:05.000Z")})
	return text.Bytes(), err
}
