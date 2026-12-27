package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"time"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

func confirmedClosure(expected Expected) updater.Closure {
	return updater.Closure{
		Desktop:     release.HelperSelfIdentity{PID: int64(expected.PID), ProcessStart: expected.ProcessStart},
		Receipt:     release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: expected.StartedAt, LastQuitSHA256: expected.LastQuitSHA256, StateIdentity: release.HelperIdentity(expected.StateIdentity)},
		ProcessGone: true, MarkerAbsent: true, Drained: true,
	}
}

// Offline observes a previously completed Desktop lifetime. The v1 quit
// receipt by itself carries no process identity. Only its original pairing
// with the startup marker can name the process to observe. The caller must
// independently hold the selected profile, promotion and installation.
type Offline struct {
	route *Verifier
	until time.Time
	state *offlineState
}

type offlineState struct {
	bound, failed bool
	first         closedPair
}

type closedPair struct {
	expected     Expected
	record, quit fingerprint
	digest       [sha256.Size]byte
}

func NewOffline(homePath string, home, state *os.File, identity Identity, until time.Time) (*Offline, error) {
	if !validHome(homePath) || home == nil || state == nil || !validIdentity(identity) || until.IsZero() {
		return nil, ErrInput
	}
	return &Offline{
		route: &Verifier{homePath: homePath, home: home, state: state, expected: Expected{StateIdentity: identity}, now: time.Now, gate: make(chan struct{}, 1), reopen: openRoute},
		until: until, state: &offlineState{},
	}, nil
}

// Closure never requests Quit. Reobserve the exact same pair around the
// native absence check. A changed pair cannot be adopted by a later call.
func (o *Offline) Closure(ctx context.Context, observer ProcessObserver) (updater.Closure, error) {
	if ctx == nil || o == nil || o.route == nil || o.state == nil || nilObserver(observer) {
		return updater.Closure{}, ErrDependency
	}
	ctx, cancel := context.WithDeadline(ctx, o.until)
	defer cancel()
	v := o.route
	var pair closedPair
	err := v.withFiles(ctx, []*os.File{v.home, v.state}, func(fds []int) error {
		if o.state.failed {
			return ErrQuitChanged
		}
		o.state.failed = true
		if err := v.verifyRoute(ctx, fds[0], fds[1]); err != nil {
			return err
		}
		state := fds[1]
		first, err := v.readClosed(ctx, state)
		if err != nil {
			return err
		}
		if o.state.bound && first != o.state.first {
			return ErrQuitChanged
		}
		check := Verifier{expected: first.expected, process: observer, now: v.now}
		if err := check.verifyClosed(ctx, state); err != nil {
			return err
		}
		last, err := v.readClosed(ctx, state)
		if err != nil {
			return err
		}
		if last != first {
			return ErrQuitChanged
		}
		pair = first
		return v.verifyRoute(ctx, fds[0], fds[1])
	}, func() {
		o.state.first, o.state.bound, o.state.failed = pair, true, false
	})
	if err != nil {
		return updater.Closure{}, err
	}
	return confirmedClosure(pair.expected), nil
}

func (v *Verifier) readClosed(ctx context.Context, state int) (closedPair, error) {
	var zero closedPair
	if _, exists, err := named(ctx, state, "running.json", ErrProcessUnknown); err != nil {
		return zero, err
	} else if exists {
		return zero, ErrRunningMarker
	}
	record, ok, err := named(ctx, state, "last-closed.json", ErrQuitChanged)
	if err != nil {
		return zero, err
	}
	if !ok || !record.privateFile() {
		return zero, ErrQuitChanged
	}
	data, err := readRecord(ctx, state, "last-closed.json", maxRecord)
	if err != nil {
		return zero, err
	}
	e, id, err := parseClosedReceipt(data)
	if err != nil {
		return zero, err
	}
	if e.StateIdentity != v.expected.StateIdentity {
		return zero, ErrStateChanged
	}
	quit, ok, err := named(ctx, state, "last-quit.json", ErrQuitChanged)
	if err != nil {
		return zero, err
	}
	if !ok || !quit.privateFile() || !quit.matches(id) {
		return zero, ErrQuitChanged
	}
	raw, err := readQuit(ctx, state)
	if err != nil {
		return zero, err
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != e.LastQuitSHA256 {
		return zero, ErrQuitDigest
	}
	at, err := quitTimestamp(raw)
	if err != nil {
		return zero, err
	}
	started, ok := timestamp(e.StartedAt)
	if !ok || v.now == nil {
		return zero, ErrQuitInvalid
	}
	if err = verifyQuitTime(at, &started, v.now()); err != nil {
		return zero, err
	}
	for _, entry := range []struct {
		name string
		pin  fingerprint
	}{{"last-quit.json", quit}, {"last-closed.json", record}} {
		current, present, err := named(ctx, state, entry.name, ErrQuitChanged)
		if err != nil {
			return zero, err
		}
		if !present || current != entry.pin {
			return zero, ErrQuitChanged
		}
	}
	if _, exists, err := named(ctx, state, "running.json", ErrProcessUnknown); err != nil {
		return zero, err
	} else if exists {
		return zero, ErrRunningMarker
	}
	return closedPair{expected: e, record: record, quit: quit, digest: sha256.Sum256(data)}, nil
}
