package inspection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	inspectionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/pipe"
)

// streams records what the terminal recorder does with its streams.
type streams struct {
	in        io.Reader
	reads     int
	closedIn  int
	out       bytes.Buffer
	writes    int
	closedOut int
}

func (s *streams) Read(p []byte) (int, error) {
	s.reads++
	if s.in == nil {
		return 0, io.EOF
	}
	return s.in.Read(p)
}

type input struct {
	*streams
}

func (i input) Close() error { i.closedIn++; return nil }

type output struct {
	*streams
}

func (o output) Write(p []byte) (int, error) { o.writes++; return o.out.Write(p) }
func (o output) Close() error                { o.closedOut++; return nil }

func terminalArgs() []string {
	return []string{"--profile", "profile", "--profile-root", "/private/tmp/terminal-only", "--profile-device", "1", "--profile-inode", "9007199254740993", "--receipt-fd=3"}
}

func terminalJSON() string {
	digest := strings.Repeat("ab", 32)
	return `{"handoffId":"handoff","receiptDigest":"` + digest + `","ackDigest":"` + digest + `","backendGeneration":"generation","hostLifetimeId":"host","childLaunchId":"child","exitCode":"0","signal":"","forced":false}`
}

const usage = "Usage of record-native-terminal:\n  -profile string\n    \texact backend profile ID\n  -profile-device string\n    \tselected root device, canonical decimal\n  -profile-inode string\n    \tselected root inode, canonical decimal\n  -profile-root string\n    \tselected existing physical private profile root\n  -receipt-fd string\n    \tinherited confirmation descriptor, must be 3\n"

// record-native-terminal before the record: flags, among them the mandatory
// --receipt-fd=3, then the claim of its descriptor, then the device and inode
// spellings, refuse with exit 2 before standard input is read; the flag
// package's own refusals print its usage, every other refusal is silent. The
// flag package's spellings are accepted as they are: a single dash, "=" and a
// repeated flag. Standard input is read to at most 8192 bytes and must be one
// valid CoreTerminalObservation; anything else exits 2 silently. An accepted
// observation reaches the record once; its refusal exits 1 with the one
// diagnostic line. Neither stream is closed and stdout is never written on
// these paths.
func TestTerminalRefusesBeforeTheRecord(t *testing.T) {
	valid := terminalJSON()
	refused := "farol terminal record: refused or unknown\n"
	type row struct {
		name        string
		args        []string
		stdin       string
		code        int
		read        bool
		diagnostics string
	}
	args := terminalArgs()
	with := func(i int, value string) []string {
		a := append([]string(nil), args...)
		a[i] = value
		return a
	}
	rows := []row{
		{"accepted", args, valid, 1, true, refused},
		{"extra-argument", append(append([]string(nil), args...), "extra"), valid, 2, false, ""},
		{"expected-build", append(append([]string(nil), args...), "--expected-build", build), valid, 2, false, "flag provided but not defined: -expected-build\n" + usage},
		{"help", []string{"-h"}, valid, 2, false, usage},
		{"missing-device", append(args[:6:6], "--receipt-fd=3"), valid, 2, false, ""},
		{"missing-receipt-fd", args[:8], valid, 2, false, ""},
		{"receipt-fd-separate", append(args[:8:8], "--receipt-fd", "3"), valid, 1, true, refused},
		{"receipt-fd-last-wins", append(append([]string(nil), args...), "--receipt-fd=4"), valid, 2, false, ""},
		{"empty-profile", with(1, ""), valid, 1, true, refused},
		{"single-dash", with(0, "-profile"), valid, 1, true, refused},
		{"repeated", append(append([]string(nil), args...), "--profile", "other"), valid, 1, true, refused},
	}
	for _, v := range []string{"", "0", "01", "+1", "-1", "18446744073709551616", " 1"} {
		rows = append(rows, row{"device=" + v, with(5, v), valid, 2, false, ""}, row{"inode=" + v, with(7, v), valid, 2, false, ""})
	}
	for _, v := range []string{"", "0", "1", "4", "03", "+3", "3 ", "-1", "33"} {
		rows = append(rows, row{"receipt-fd=" + v, with(8, "--receipt-fd="+v), valid, 2, false, ""})
	}
	padded := valid + strings.Repeat(" ", 8192-len(valid))
	rows = append(rows,
		row{"stdin-8192", args, padded, 1, true, refused},
		row{"stdin-8193", args, padded + " ", 2, true, ""},
		// The schema bounds exitCode to 11 bytes of an optional sign and digits;
		// its int32 range and canonical spelling are judged by the record.
		row{"exit-11-bytes", args, strings.Replace(valid, `"exitCode":"0"`, `"exitCode":"-2147483649"`, 1), 1, true, refused},
		row{"exit-leading-zero", args, strings.Replace(valid, `"exitCode":"0"`, `"exitCode":"01"`, 1), 1, true, refused},
	)
	for name, stdin := range map[string]string{
		"empty":      "",
		"truncated":  "{",
		"null":       "null",
		"array":      "[]",
		"duplicate":  strings.Replace(valid, `"forced":false`, `"forced":false,"forced":true`, 1),
		"unknown":    strings.Replace(valid, `"forced":false`, `"forced":false,"other":1`, 1),
		"second":     valid + valid,
		"exit-text":  strings.Replace(valid, `"exitCode":"0"`, `"exitCode":"x"`, 1),
		"exit-long":  strings.Replace(valid, `"exitCode":"0"`, `"exitCode":"-21474836480"`, 1),
		"signal":     strings.Replace(valid, `"signal":""`, `"signal":"TERM"`, 1),
		"handoff-id": strings.Replace(valid, `"handoffId":"handoff"`, `"handoffId":""`, 1),
		"forced":     strings.Replace(valid, `"forced":false`, `"forced":"false"`, 1),
		"case":       strings.Replace(valid, `"forced"`, `"Forced"`, 1),
	} {
		rows = append(rows, row{"stdin-" + name, args, stdin, 2, true, ""})
	}
	for _, field := range []string{"handoffId", "receiptDigest", "ackDigest", "backendGeneration", "hostLifetimeId", "childLaunchId", "exitCode", "signal", "forced"} {
		var object map[string]any
		if err := json.Unmarshal([]byte(valid), &object); err != nil {
			t.Fatal(err)
		}
		delete(object, field)
		raw, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row{"absent-" + field, args, string(raw), 2, true, ""})
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			s := &streams{in: strings.NewReader(r.stdin)}
			var diagnostics bytes.Buffer
			calls := 0
			host := &confirmation{}
			d := dependencies()
			d.Confirmation = host.claim
			d.Now = func() time.Time {
				if calls != 0 || s.reads == 0 {
					t.Error("the deadline started outside parsing's end")
				}
				return time.Now()
			}
			d.Record = func(context.Context, inspectionsvc.RecordTerminalCommand, func(recovery.Acknowledgement) error) (*inspectionsvc.RecordTerminalResult, error) {
				calls++
				return nil, errors.New("refused")
			}
			code := NewTerminal(d).Run(r.args, input{s}, output{s}, &diagnostics)
			if code != r.code || (s.reads != 0) != r.read || diagnostics.String() != r.diagnostics || s.writes != 0 || s.closedIn != 0 || s.closedOut != 0 || calls != map[bool]int{true: 1}[r.code == 1] {
				t.Fatalf("exit %d, reads %d, writes %d, closed %d/%d, records %d, diagnostics %q", code, s.reads, s.writes, s.closedIn, s.closedOut, calls, diagnostics.String())
			}
			// Only an accepted --receipt-fd claims the descriptor, which every
			// later return releases unread.
			claimed := 0
			if r.code == 1 || r.read || strings.HasPrefix(r.name, "device=") || strings.HasPrefix(r.name, "inode=") || r.name == "missing-device" {
				claimed = 1
			}
			if host.claims != claimed || host.closes != claimed || host.reads != 0 {
				t.Fatalf("claims %d, releases %d, confirmations read %d", host.claims, host.closes, host.reads)
			}
		})
	}
}

// A descriptor that cannot be claimed exits 2 silently: standard input is not
// read and nothing is recorded.
func TestTerminalWithoutItsDescriptorDoesNothing(t *testing.T) {
	d := dependencies()
	d.Confirmation = func() (Confirmation, error) { return nil, io.ErrUnexpectedEOF }
	d.Record = func(context.Context, inspectionsvc.RecordTerminalCommand, func(recovery.Acknowledgement) error) (*inspectionsvc.RecordTerminalResult, error) {
		t.Error("recorded without a confirmation channel")
		return nil, errors.New("refused")
	}
	s := &streams{in: strings.NewReader(terminalJSON())}
	var diagnostics bytes.Buffer
	if code := NewTerminal(d).Run(terminalArgs(), input{s}, output{s}, &diagnostics); code != 2 || s.reads != 0 || s.writes != 0 || diagnostics.Len() != 0 {
		t.Fatal(code, s.reads, s.writes, diagnostics.String())
	}
}

// A standard input that fails to read exits 2 silently, releases the claimed
// descriptor unread and records nothing.
func TestTerminalFailedObservationReadRecordsNothing(t *testing.T) {
	host := &confirmation{}
	d := dependencies()
	d.Confirmation = host.claim
	d.Record = func(context.Context, inspectionsvc.RecordTerminalCommand, func(recovery.Acknowledgement) error) (*inspectionsvc.RecordTerminalResult, error) {
		t.Error("recorded without an observation")
		return nil, errors.New("refused")
	}
	s := &streams{in: iotest.ErrReader(io.ErrClosedPipe)}
	var diagnostics bytes.Buffer
	if code := NewTerminal(d).Run(terminalArgs(), input{s}, output{s}, &diagnostics); code != 2 || s.writes != 0 || diagnostics.Len() != 0 || host.claims != 1 || host.closes != 1 || host.reads != 0 {
		t.Fatal(code, s.writes, diagnostics.String(), host.claims, host.closes, host.reads)
	}
}

// The record receives the flags' profile and every observed fact as given,
// under a deadline exactly 2 s from its start; its one reply is the
// acknowledgement as one JSON line in one write, after which standard output is
// closed. The reply succeeds only if the confirmation, read to its end by the
// same deadline, is exactly that line. A failed or short write, a failed close,
// a failed read and any other confirmation are the reply's error. RunTerminal notifies SIGPIPE, which starts Go's
// process-wide signal goroutine on first use, so its tests never run inside a
// synctest bubble: a fixed clock pins the deadline instead.
func TestTerminalRecordsTheObservationAndRepliesOneLine(t *testing.T) {
	const line = `{"handoffId":"handoff","receiptDigest":"r","ackDigest":"a"}` + "\n"
	closeFailed, readFailed := errors.New("close"), errors.New("no end of file")
	echoes := map[string]string{
		"exact":        line,
		"empty":        "",
		"wrong":        strings.Replace(line, `"a"`, `"b"`, 1),
		"doubled":      line + line,
		"unterminated": strings.TrimSuffix(line, "\n"),
	}
	for _, kind := range []string{"exact", "short", "vanished", "refused", "close-failed", "read-failed", "empty", "wrong", "doubled", "unterminated"} {
		t.Run(kind, func(t *testing.T) {
			out := &writer{}
			host := &confirmation{}
			host.echo = func() ([]byte, error) {
				if out.closed != 1 || len(out.writes) != 1 {
					t.Error("the confirmation was read before the reply was closed", out.closed, len(out.writes))
				}
				if kind == "read-failed" {
					return []byte(line), readFailed
				}
				return []byte(echoes[kind]), nil
			}
			switch kind {
			case "close-failed":
				out.closing = closeFailed
			case "short":
				out.answer = func(p []byte) (int, error) { return len(p) - 1, nil }
			case "vanished":
				out.answer = func([]byte) (int, error) { return 0, io.ErrClosedPipe }
			}
			raw := strings.Replace(strings.Replace(terminalJSON(), `"exitCode":"0"`, `"exitCode":""`, 1), `"forced":false`, `"forced":true`, 1)
			raw = strings.Replace(raw, `"signal":""`, `"signal":"SIGKILL"`, 1)
			started := time.Now()
			var replied error
			d := dependencies()
			d.Confirmation = host.claim
			d.Now = func() time.Time { return started }
			d.Record = func(ctx context.Context, c inspectionsvc.RecordTerminalCommand, acknowledge func(recovery.Acknowledgement) error) (*inspectionsvc.RecordTerminalResult, error) {
				if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(started.Add(2*time.Second)) {
					t.Errorf("deadline %v, want %v", deadline, started.Add(2*time.Second))
				}
				digest := strings.Repeat("ab", 32)
				if c.Profile != (recovery.RecoveryProfile{
					ProfileID: "profile",
					Root:      "/private/tmp/terminal-only",
					Device:    1,
					Inode:     9007199254740993,
				}) ||
					c.Observation != (recovery.TerminalObservation{
						HandoffID:         "handoff",
						ReceiptDigest:     digest,
						AckDigest:         digest,
						BackendGeneration: "generation",
						HostLifetimeID:    "host",
						ChildLaunchID:     "child",
						Signal:            "SIGKILL",
						Forced:            true,
					}) {
					t.Errorf("crossed record %+v", c)
				}
				if kind == "refused" {
					return nil, errors.New("refused")
				}
				replied = acknowledge(recovery.Acknowledgement{
					HandoffID:     "handoff",
					ReceiptDigest: "r",
					AckDigest:     "a",
				})
				if replied != nil {
					return nil, replied
				}
				return &inspectionsvc.RecordTerminalResult{}, nil
			}
			var diagnostics bytes.Buffer
			code := RunTerminal(d, terminalArgs(), strings.NewReader(raw), out, &diagnostics)
			want := map[string]struct {
				code    int
				writes  int
				reads   int
				replied error
			}{
				"exact":        {0, 1, 1, nil},
				"short":        {1, 1, 0, io.ErrShortWrite},
				"vanished":     {1, 1, 0, io.ErrClosedPipe},
				"refused":      {1, 0, 0, nil},
				"close-failed": {1, 1, 0, closeFailed},
				"read-failed":  {1, 1, 1, readFailed},
				"empty":        {1, 1, 1, errUnconfirmed},
				"wrong":        {1, 1, 1, errUnconfirmed},
				"doubled":      {1, 1, 1, errUnconfirmed},
				"unterminated": {1, 1, 1, errUnconfirmed},
			}[kind]
			diagnostic := ""
			if want.code == 1 {
				diagnostic = "farol terminal record: refused or unknown\n"
			}
			if code != want.code || len(out.writes) != want.writes || replied != want.replied || diagnostics.String() != diagnostic {
				t.Fatalf("exit %d, writes %d, reply %v, diagnostics %q", code, len(out.writes), replied, diagnostics.String())
			}
			if want.writes == 1 && string(out.writes[0]) != line {
				t.Fatalf("reply changed: %q", out.writes[0])
			}
			if host.claims != 1 || host.closes != 1 || host.reads != want.reads {
				t.Fatalf("claims %d, releases %d, reads %d", host.claims, host.closes, host.reads)
			}
			if want.reads == 1 && (!host.deadline.Equal(started.Add(2*time.Second)) || host.maximum != int64(len(line))) {
				t.Fatal("confirmation read under another bound", host.deadline, host.maximum)
			}
		})
	}
}

// The confirmation over a real claimed pipe: only the exact line, ended in
// time, confirms. A peer that sends nothing, other bytes, the line twice, never
// ends the stream, or answers after the deadline does not.
func TestTerminalConfirmationOverARealPipe(t *testing.T) {
	const line = `{"handoffId":"handoff","receiptDigest":"r","ackDigest":"a"}` + "\n"
	const budget = 400 * time.Millisecond
	for _, kind := range []string{"exact", "empty", "wrong", "doubled", "missing-end", "late"} {
		t.Run(kind, func(t *testing.T) {
			var ends [2]int
			if err := syscall.Pipe(ends[:]); err != nil {
				t.Fatal(err)
			}
			host := os.NewFile(uintptr(ends[1]), "synthetic-host")
			defer host.Close()
			answered := make(chan struct{})
			out := &writer{}
			d := dependencies()
			d.Confirmation = func() (Confirmation, error) { return pipe.Claim(ends[0], "synthetic-confirmation") }
			// The command's deadline is budget from its start.
			d.Now = func() time.Time { return time.Now().Add(budget - TerminalTimeout) }
			d.Record = func(_ context.Context, c inspectionsvc.RecordTerminalCommand, acknowledge func(recovery.Acknowledgement) error) (*inspectionsvc.RecordTerminalResult, error) {
				go func() {
					defer close(answered)
					switch kind {
					case "exact":
						host.WriteString(line)
					case "wrong":
						host.WriteString(strings.Replace(line, `"a"`, `"b"`, 1))
					case "doubled":
						host.WriteString(line + line)
					case "missing-end":
						host.WriteString(line)
						return
					case "late":
						time.Sleep(budget + 200*time.Millisecond)
						host.WriteString(line)
					}
					host.Close()
				}()
				if err := acknowledge(recovery.Acknowledgement{
					HandoffID:     "handoff",
					ReceiptDigest: "r",
					AckDigest:     "a",
				}); err != nil {
					return nil, err
				}
				return &inspectionsvc.RecordTerminalResult{}, nil
			}
			var diagnostics bytes.Buffer
			started := time.Now()
			code := RunTerminal(d, terminalArgs(), strings.NewReader(terminalJSON()), out, &diagnostics)
			elapsed := time.Since(started)
			<-answered
			if (code == 0) != (kind == "exact") || out.closed != 1 {
				t.Fatal("exit", code, out.closed, diagnostics.String())
			}
			if (kind == "missing-end" || kind == "late") && (elapsed < budget-100*time.Millisecond || elapsed > budget+time.Second) {
				t.Fatal("the confirmation was not bounded by the command's deadline", elapsed)
			}
		})
	}
}

const build = "build-1"

func dependencies() Deps {
	return Deps{Now: time.Now}
}

// writer records every Write call of a command's one output line and answers
// it as its observer would: exactly, short, vanished or after a delay.
type writer struct {
	writes [][]byte
	answer func(p []byte) (int, error)
	closed int
	// closing is the error Close returns.
	closing error
}

func (w *writer) Close() error {
	w.closed++
	return w.closing
}

func (w *writer) Write(p []byte) (int, error) {
	w.writes = append(w.writes, append([]byte(nil), p...))
	if w.answer == nil {
		return len(p), nil
	}
	return w.answer(p)
}

// confirmation is the host's side of one claimed confirmation channel. echo
// answers the read; without it the read fails.
type confirmation struct {
	claims   int
	reads    int
	closes   int
	deadline time.Time
	maximum  int64
	echo     func() ([]byte, error)
}

func (c *confirmation) claim() (Confirmation, error) {
	c.claims++
	return c, nil
}
func (c *confirmation) Read(deadline time.Time, maximum int64) ([]byte, error) {
	c.reads++
	c.deadline, c.maximum = deadline, maximum
	if c.echo == nil {
		return nil, io.ErrUnexpectedEOF
	}
	return c.echo()
}
func (c *confirmation) Close() error { c.closes++; return nil }
