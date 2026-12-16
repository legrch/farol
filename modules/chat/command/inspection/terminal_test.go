package inspection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/services/inspection"
)

// streams records what the terminal recorder does with its streams.
type streams struct {
	in                io.Reader
	reads, closedIn   int
	out               bytes.Buffer
	writes, closedOut int
}

func (s *streams) Read(p []byte) (int, error) {
	s.reads++
	if s.in == nil {
		return 0, io.EOF
	}
	return s.in.Read(p)
}

type input struct{ *streams }

func (i input) Close() error { i.closedIn++; return nil }

type output struct{ *streams }

func (o output) Write(p []byte) (int, error) { o.writes++; return o.out.Write(p) }
func (o output) Close() error                { o.closedOut++; return nil }

func terminalArgs() []string {
	return []string{"--profile", "profile", "--profile-root", "/private/tmp/terminal-only", "--profile-device", "1", "--profile-inode", "9007199254740993"}
}

func terminalJSON() string {
	digest := strings.Repeat("ab", 32)
	return `{"handoffId":"handoff","receiptDigest":"` + digest + `","ackDigest":"` + digest + `","backendGeneration":"generation","hostLifetimeId":"host","childLaunchId":"child","exitCode":"0","signal":"","forced":false}`
}

const usage = "Usage of record-native-terminal:\n  -profile string\n    \texact backend profile ID\n  -profile-device string\n    \tselected root device, canonical decimal\n  -profile-inode string\n    \tselected root inode, canonical decimal\n  -profile-root string\n    \tselected existing physical private profile root\n"

// record-native-terminal before the record: flags, then the device and inode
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
		{"missing-device", args[:6], valid, 2, false, ""},
		{"empty-profile", with(1, ""), valid, 1, true, refused},
		{"single-dash", with(0, "-profile"), valid, 1, true, refused},
		{"repeated", append(append([]string(nil), args...), "--profile", "other"), valid, 1, true, refused},
	}
	for _, v := range []string{"", "0", "01", "+1", "-1", "18446744073709551616", " 1"} {
		rows = append(rows, row{"device=" + v, with(5, v), valid, 2, false, ""}, row{"inode=" + v, with(7, v), valid, 2, false, ""})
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
		"empty": "", "truncated": "{", "null": "null", "array": "[]",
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
			d := dependencies()
			d.Now = func() time.Time {
				if calls != 0 || s.reads == 0 {
					t.Error("the deadline started outside parsing's end")
				}
				return time.Now()
			}
			d.Record = func(context.Context, inspection.RecordCommand) (*inspection.RecordResult, error) {
				calls++
				return nil, errors.New("refused")
			}
			code := NewTerminal(d).Run(r.args, input{s}, output{s}, &diagnostics)
			if code != r.code || (s.reads != 0) != r.read || diagnostics.String() != r.diagnostics || s.writes != 0 || s.closedIn != 0 || s.closedOut != 0 || calls != map[bool]int{true: 1}[r.code == 1] {
				t.Fatalf("exit %d, reads %d, writes %d, closed %d/%d, records %d, diagnostics %q", code, s.reads, s.writes, s.closedIn, s.closedOut, calls, diagnostics.String())
			}
		})
	}
}

// The record receives the flags' profile and every observed fact as given,
// under a deadline exactly 2 s from its start; its one reply is the
// acknowledgement as one JSON line in one write, and a failed or short write
// is the reply's error. RunTerminal notifies SIGPIPE, which starts Go's
// process-wide signal goroutine on first use, so its tests never run inside a
// synctest bubble: a fixed clock pins the deadline instead.
func TestTerminalRecordsTheObservationAndRepliesOneLine(t *testing.T) {
	for _, kind := range []string{"exact", "short", "vanished", "refused"} {
		t.Run(kind, func(t *testing.T) {
			out := &writer{}
			switch kind {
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
			d.Now = func() time.Time { return started }
			d.Record = func(ctx context.Context, c inspection.RecordCommand) (*inspection.RecordResult, error) {
				if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(started.Add(2*time.Second)) {
					t.Errorf("deadline %v, want %v", deadline, started.Add(2*time.Second))
				}
				digest := strings.Repeat("ab", 32)
				if c.Profile != (port.RecoveryProfile{ProfileID: "profile", Root: "/private/tmp/terminal-only", Device: 1, Inode: 9007199254740993}) ||
					c.Observation != (port.TerminalObservation{HandoffID: "handoff", ReceiptDigest: digest, AckDigest: digest, BackendGeneration: "generation", HostLifetimeID: "host", ChildLaunchID: "child", Signal: "SIGKILL", Forced: true}) {
					t.Errorf("crossed record %+v", c)
				}
				if kind == "refused" {
					return nil, errors.New("refused")
				}
				replied = c.Acknowledge(port.RecoveryAcknowledgement{HandoffID: "handoff", ReceiptDigest: "r", AckDigest: "a"})
				if replied != nil {
					return nil, replied
				}
				return &inspection.RecordResult{}, nil
			}
			var diagnostics bytes.Buffer
			code := RunTerminal(d, terminalArgs(), strings.NewReader(raw), out, &diagnostics)
			want := map[string]struct {
				code    int
				writes  int
				replied error
			}{"exact": {0, 1, nil}, "short": {1, 1, io.ErrShortWrite}, "vanished": {1, 1, io.ErrClosedPipe}, "refused": {1, 0, nil}}[kind]
			diagnostic := ""
			if want.code == 1 {
				diagnostic = "farol terminal record: refused or unknown\n"
			}
			if code != want.code || len(out.writes) != want.writes || replied != want.replied || diagnostics.String() != diagnostic {
				t.Fatalf("exit %d, writes %d, reply %v, diagnostics %q", code, len(out.writes), replied, diagnostics.String())
			}
			if want.writes == 1 && string(out.writes[0]) != `{"handoffId":"handoff","receiptDigest":"r","ackDigest":"a"}`+"\n" {
				t.Fatalf("reply changed: %q", out.writes[0])
			}
		})
	}
}
