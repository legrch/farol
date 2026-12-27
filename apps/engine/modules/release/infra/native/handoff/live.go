package handoff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"io"
	"math"
	"os"
	"time"
)

// Live is the original running-marker/Quit owner for live and offline helpers.
// It can report the closed predecessor it witnessed but has no inherited
// lease or effect capability. The caller retains authoritative custody.
type Live struct {
	route *Verifier
	wait  capability.ProcessWaiter
	until time.Time
	state *liveState
}

// Copies retain the same one-shot attempts and receipt/marker witnesses. The
// original route gate serializes this state with borrowed native operations.
type liveState struct {
	captured, confirmed, exited                         bool
	markerAttempt, markerCaptured, waitAttempt, stopped bool
	started                                             string
	booted                                              *int64
	quitDigest                                          [32]byte
	quitBound                                           bool
	markerDigest                                        [32]byte
}

const errRunMarkerMismatch Code = "run_marker_mismatch"

func NewLive(homePath string, home, state *os.File, identity Identity, pid int, start string, wait capability.ProcessWaiter, until time.Time) (*Live, error) {
	if home == nil || state == nil || !validHome(homePath) || !validIdentity(identity) || until.IsZero() || pid <= 1 || !validText(start, 128) || wait == nil {
		return nil, ErrInput
	}
	return &Live{state: &liveState{}, route: &Verifier{homePath: homePath, home: home, state: state, expected: Expected{StateIdentity: identity, PID: pid, ProcessStart: start}, now: time.Now, gate: make(chan struct{}, 1), reopen: openRoute}, wait: wait, until: until}, nil
}

func (l *Live) run(ctx context.Context, fn func(context.Context, int, int) error) error {
	return l.observe(ctx, fn, nil)
}

func (l *Live) observe(ctx context.Context, fn func(context.Context, int, int) error, complete func()) error {
	if l == nil || l.route == nil || l.state == nil || ctx == nil {
		return ErrDependency
	}
	ctx, cancel := context.WithDeadline(ctx, l.until)
	defer cancel()
	v := l.route
	return v.withFiles(ctx, []*os.File{v.home, v.state}, func(fds []int) error {
		if err := v.verifyRoute(ctx, fds[0], fds[1]); err != nil {
			return err
		}
		if err := fn(ctx, fds[0], fds[1]); err != nil {
			return err
		}
		return v.verifyRoute(ctx, fds[0], fds[1])
	}, complete)
}

// CaptureMarker consumes the single original marker observation. The strict
// parser and before/held/named physical checks belong to this handoff owner.
func (l *Live) CaptureMarker(ctx context.Context) error {
	return l.observe(ctx, func(ctx context.Context, _ int, state int) error {
		if l.state.markerAttempt {
			return ErrRunningMarker
		}
		l.state.markerAttempt = true
		data, err := readRecord(ctx, state, "running.json", 4096)
		if err != nil {
			return err
		}
		at, booted, err := liveMarker(data, l.route.expected.PID, l.route.expected.ProcessStart)
		if err != nil {
			return err
		}
		if err := canceled(ctx); err != nil {
			return err
		}
		l.state.started, l.state.booted, l.state.markerCaptured = at, booted, true
		l.state.markerDigest = sha256.Sum256(data)
		return nil
	}, func() { l.state.captured = true })
}

// Started is the start of the desktop as its captured marker has it.
func (l *Live) Started() string { return l.state.started }

// bootTolerance is SAME_BOOT_TOLERANCE_MS of the desktop, which writes the time.
const bootTolerance = 5_000

// SameBoot is whether the captured marker was written since this machine
// started at now, in milliseconds. A marker without that time proves nothing.
func (l *Live) SameBoot(now int64) bool {
	at := l.state.booted
	return at != nil && now > 0 && max(*at-now, now-*at) <= bootTolerance
}

// Running reads whom the run marker names, 0 without a marker, and the digest of
// the last quit receipt, empty without one. It proves neither to be true.
func Running(ctx context.Context, state *os.File) (pid int, receipt string, err error) {
	if err := canceled(ctx); err != nil {
		return 0, "", err
	}
	if state == nil {
		return 0, "", ErrDependency
	}
	raw, err := native(ctx).conn(state)
	if err != nil {
		return 0, "", nativeFailure(ctx, ErrDescriptor, err)
	}
	var observed error
	err = raw.Control(func(fd uintptr) { pid, receipt, observed = running(ctx, int(fd)) })
	if err != nil {
		return 0, "", nativeFailure(ctx, ErrDescriptor, err, observed)
	}
	return pid, receipt, observed
}

func running(ctx context.Context, state int) (pid int, receipt string, err error) {
	if _, present, err := named(ctx, state, "running.json", ErrRunningMarker); err != nil || !present {
		return 0, "", err
	}
	data, err := readRecord(ctx, state, "running.json", 4096)
	if err != nil {
		return 0, "", err
	}
	fields, err := recordFields(data)
	if err != nil || json.Unmarshal(fields["pid"], &pid) != nil || pid <= 1 {
		return 0, "", errRunMarkerMismatch
	}
	if _, present, err := named(ctx, state, "last-quit.json", ErrQuitChanged); err != nil || !present {
		return pid, "", err
	}
	if data, err = readQuit(ctx, state); err != nil {
		return 0, "", err
	}
	sum := sha256.Sum256(data)
	return pid, hex.EncodeToString(sum[:]), nil
}

// liveMarker returns the start of the desktop and, unless it is null, the start
// of the machine that the marker has.
func liveMarker(data []byte, expectedPID int, expectedStart string) (string, *int64, error) {
	fields, err := recordFields(data)
	if err != nil || len(fields) != 5 || !bytes.Equal(bytes.TrimSpace(fields["schema"]), []byte("1")) {
		return "", nil, errRunMarkerMismatch
	}
	var pid int
	var start, at string
	_, bootPresent := fields["bootTime"]
	// Match the current producer's value schema. These fields still supply no
	// process or lease authentication; the original native owners supply that.
	if !bootPresent || json.Unmarshal(fields["pid"], &pid) != nil || pid != expectedPID || json.Unmarshal(fields["processStart"], &start) != nil || json.Unmarshal(fields["startedAt"], &at) != nil || !updater.SameStart(start, at, expectedStart, time.Local) {
		return "", nil, errRunMarkerMismatch
	}
	boot := bytes.TrimSpace(fields["bootTime"])
	var bootMillis float64
	if !bytes.Equal(boot, []byte("null")) && (json.Unmarshal(boot, &bootMillis) != nil || bootMillis < 0 || bootMillis > 9007199254740991 || math.Trunc(bootMillis) != bootMillis) {
		return "", nil, errRunMarkerMismatch
	}
	parsed, ok := timestamp(at)
	if !ok || parsed.UTC().Format("2006-01-02T15:04:05.000Z") != at {
		return "", nil, errRunMarkerMismatch
	}
	if bytes.Equal(boot, []byte("null")) {
		return at, nil, nil
	}
	booted := int64(bootMillis)
	return at, &booted, nil
}

func (l *Live) ConfirmIdentity(ctx context.Context) error {
	return l.observe(ctx, func(ctx context.Context, _ int, _ int) error {
		if !l.state.markerCaptured {
			return ErrRunningMarker
		}
		return l.wait.ConfirmIdentity(ctx, l.until)
	}, func() { l.state.confirmed = l.state.captured && !l.state.waitAttempt && !l.state.stopped })
}

// CheckMarker rechecks the original marker without adopting a replacement or
// consuming another process confirmation.
func (l *Live) CheckMarker(ctx context.Context) error {
	return l.run(ctx, func(ctx context.Context, _ int, state int) error {
		if !l.state.markerCaptured || l.state.stopped {
			return ErrRunningMarker
		}
		data, err := readRecord(ctx, state, "running.json", 4096)
		if err != nil {
			return err
		}
		if sha256.Sum256(data) != l.state.markerDigest {
			return ErrRunningMarker
		}
		return nil
	})
}

// WaitExit observes only the already positively identified original process.
// Its timeout/unknown state is never converted into a closed predecessor proof.
func (l *Live) WaitExit(ctx context.Context, originalUntil time.Time) error {
	if ctx == nil {
		return ErrDependency
	}
	// The wait's original end covers final route verification and joined
	// cleanup too. run independently keeps any earlier operation/caller bound.
	ctx, cancel := context.WithDeadline(ctx, originalUntil)
	defer cancel()
	return l.observe(ctx, func(ctx context.Context, _ int, _ int) error {
		if l.state.waitAttempt {
			return ErrProcessUnknown
		}
		l.state.waitAttempt = true
		until := l.until
		if originalUntil.Before(until) {
			until = originalUntil
		}
		if err := l.wait.WaitExit(ctx, until); err != nil {
			return err
		}
		if err := canceled(ctx); err != nil {
			return err
		}
		l.state.stopped = true
		return nil
	}, func() { l.state.exited = l.state.confirmed })
}

// AwaitAbsent establishes the captured process's absence after a WaitExit that
// did not. It is bounded by this owner's own bound, not by the ended wait.
func (l *Live) AwaitAbsent(ctx context.Context, until time.Time) error {
	return l.run(ctx, func(ctx context.Context, _ int, _ int) error {
		if !l.state.markerCaptured {
			return ErrRunningMarker
		}
		if err := l.wait.AwaitAbsence(ctx, until); err != nil {
			return err
		}
		l.state.stopped = true
		return nil
	})
}

// VerifyQuit follows actual WaitExit (live) or the offline owner's acquired
// promotion lease. It records the first exact confirmed receipt and never adopts
// a later replacement. This observation alone grants no writer admission.
func (l *Live) VerifyQuit(ctx context.Context, offline bool) error {
	return l.run(ctx, func(ctx context.Context, _ int, state int) error {
		return l.verifyQuit(ctx, state, offline)
	})
}

func (l *Live) verifyQuit(ctx context.Context, state int, offline bool) error {
	if !offline && (!l.state.stopped || !l.state.markerCaptured) || offline && l.state.markerAttempt {
		return ErrProcessUnknown
	}
	if _, present, err := named(ctx, state, "running.json", ErrProcessUnknown); err != nil {
		return err
	} else if present {
		return ErrRunningMarker
	}
	data, err := readQuit(ctx, state)
	if err != nil {
		return err
	}
	at, err := quitTimestamp(data)
	if err != nil {
		return err
	}
	var started *time.Time
	if !offline {
		value, _ := timestamp(l.state.started)
		started = &value
	}
	if l.route.now == nil {
		return ErrDependency
	}
	if err := canceled(ctx); err != nil {
		return err
	}
	now := l.route.now()
	if err := canceled(ctx); err != nil {
		return err
	}
	if err := verifyQuitTime(at, started, now); err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	if l.state.quitBound && digest != l.state.quitDigest {
		return ErrQuitChanged
	}
	if err := canceled(ctx); err != nil {
		return err
	}
	// Later route/absence/cleanup refusal cannot authorize adopting another
	// receipt. Rechecks retain these first physically verified bytes.
	l.state.quitDigest, l.state.quitBound = digest, true
	if _, present, err := named(ctx, state, "running.json", ErrProcessUnknown); err != nil {
		return err
	} else if present {
		return ErrRunningMarker
	}
	return canceled(ctx)
}

// Closure reports only a desktop the parent identified while running and
// observed exiting cleanly. Offline verification and a later absence after an
// inconclusive wait do not establish that chain. The caller retains custody.
func (l *Live) Closure(ctx context.Context, observer ProcessObserver) (updater.Closure, error) {
	if nilObserver(observer) {
		return updater.Closure{}, ErrDependency
	}
	var proof updater.Closure
	err := l.run(ctx, func(ctx context.Context, _ int, state int) error {
		if !l.state.exited {
			return ErrProcessUnknown
		}
		if err := l.verifyQuit(ctx, state, false); err != nil {
			return err
		}
		expected := l.route.expected
		expected.StartedAt = l.state.started
		expected.LastQuitSHA256 = hex.EncodeToString(l.state.quitDigest[:])
		// verifyClosed probes the original PID and rereads the exact receipt
		// between two marker checks, within this same borrowed route.
		v := Verifier{expected: expected, process: observer, now: l.route.now}
		if err := v.verifyClosed(ctx, state); err != nil {
			return err
		}
		proof = confirmedClosure(expected)
		return nil
	})
	if err != nil {
		return updater.Closure{}, err
	}
	return proof, nil
}

// recordFields rejects duplicate keys and replacement Unicode before decoding.
// Both original marker and Quit parsing remain within this handoff owner.
func recordFields(data []byte) (map[string]json.RawMessage, error) {
	if !strictUnicode(data) {
		return nil, ErrQuitInvalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return nil, ErrQuitInvalid
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		t, err = d.Token()
		key, ok := t.(string)
		if err != nil || !ok {
			return nil, ErrQuitInvalid
		}
		if _, exists := fields[key]; exists {
			return nil, ErrQuitInvalid
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, ErrQuitInvalid
		}
		fields[key] = value
	}
	t, err = d.Token()
	var extra any
	if err != nil || t != json.Delim('}') || d.Decode(&extra) != io.EOF {
		return nil, ErrQuitInvalid
	}
	return fields, nil
}

// CheckUpdateStopped permits only absence or the exact captured predecessor
// marker after its observed exit. Boot holds promotion through all effect fences,
// excluding startup publication once this check has admitted the generation.
func (l *Live) CheckUpdateStopped(ctx context.Context) error {
	return l.run(ctx, func(ctx context.Context, _ int, state int) error {
		_, err := l.updateMarker(ctx, state)
		return err
	})
}

func (l *Live) updateMarker(ctx context.Context, state int) (bool, error) {
	if !l.state.stopped || !l.state.markerCaptured {
		return false, ErrProcessUnknown
	}
	_, present, err := named(ctx, state, "running.json", ErrProcessUnknown)
	if err != nil || !present {
		return false, err
	}
	data, err := readRecord(ctx, state, "running.json", 4096)
	if err != nil {
		return false, err
	}
	if sha256.Sum256(data) != l.state.markerDigest {
		return false, ErrRunningMarker
	}
	return true, nil
}

// ObserveUpdateQuit is diagnostic after the original process has actually exited.
// Only its captured marker may be leftover; another generation remains a refusal.
// Offline recovery retains its separate strict VerifyQuit contract.
func (l *Live) ObserveUpdateQuit(ctx context.Context) (note string, err error) {
	err = l.run(ctx, func(ctx context.Context, _ int, state int) error {
		leftover, e := l.updateMarker(ctx, state)
		if e != nil {
			return e
		}
		if leftover {
			note = "predecessor_drain_unconfirmed"
		}
		data, e := readQuit(ctx, state)
		if e != nil {
			note = "predecessor_drain_unconfirmed"
			return nil
		}
		if _, e := quitTimestamp(data); e != nil {
			note = "predecessor_drain_unconfirmed"
		}
		return nil
	})
	return
}
