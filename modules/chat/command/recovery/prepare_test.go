package recovery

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
	"github.com/legrch/farol/modules/chat/app/services/emptyrecovery"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

const installedRoot = "/private/tmp/io.github.legrch.farol/farol-state/go-core"

// stream is a non-file stream with deadlines; it records the deadlines set.
type stream struct {
	*bytes.Buffer
	read, write *time.Time
	fail        int // fail the nth write, counting from 1
	writes      int
}

func (s *stream) SetReadDeadline(t time.Time) error  { *s.read = t; return nil }
func (s *stream) SetWriteDeadline(t time.Time) error { *s.write = t; return nil }
func (s *stream) Write(p []byte) (int, error) {
	s.writes++
	if s.writes == s.fail {
		return 0, io.ErrClosedPipe
	}
	return s.Buffer.Write(p)
}

type untouched struct{ t *testing.T }

func (u untouched) Read([]byte) (int, error)  { u.t.Fatal("read"); return 0, nil }
func (u untouched) Write([]byte) (int, error) { u.t.Fatal("wrote"); return 0, nil }

var prepared = port.HandoffPublication{HandoffID: "handoff", ReceiptDigest: [32]byte{7}}

func ackLine(t *testing.T, p port.HandoffPublication) string {
	t.Helper()
	raw, err := json.Marshal(struct{ Publication port.HandoffPublication }{p})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + "\n"
}

// run runs the Dev preparation over stdin with a service that publishes the
// fixed publication and acknowledges exactly what the host returned.
func run(t *testing.T, stdin string, out *stream, now time.Time) (code int, diagnostics string, host port.HandoffPublication, hostErr error) {
	t.Helper()
	return runPublication(t, prepared, stdin, out, now)
}

// runPublication is run for a service that publishes publication.
func runPublication(t *testing.T, prepared port.HandoffPublication, stdin string, out *stream, now time.Time) (code int, diagnostics string, host port.HandoffPublication, hostErr error) {
	t.Helper()
	var read, write time.Time
	in := &stream{Buffer: bytes.NewBufferString(stdin), read: &read, write: &write}
	out.read, out.write = &read, &write
	var diag bytes.Buffer
	d := Dependencies{BuildID: build, Now: func() time.Time { return now }, Prepare: func(ctx context.Context, cmd emptyrecovery.PrepareCommand) (*emptyrecovery.PrepareResult, error) {
		if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(now.Add(Timeout)) || !read.Equal(deadline) || !write.Equal(deadline) {
			t.Fatalf("deadline %v, read %v, write %v", deadline, read, write)
		}
		host, hostErr = cmd.Host(prepared)
		if hostErr != nil || host != prepared {
			return nil, errors.Join(handoff.Unknown, hostErr)
		}
		return &emptyrecovery.PrepareResult{Acknowledgement: port.RecoveryAcknowledgement{HandoffID: "handoff", ReceiptDigest: "07", AckDigest: "09"}}, nil
	}}
	code = RunPrepare(d, flags(devRoot), in, out, &diag, false)
	return code, diag.String(), host, hostErr
}

func TestPrepareStartsItsDeadlineAtEntry(t *testing.T) {
	reads := 0
	d := Dependencies{BuildID: build, Now: func() time.Time { reads++; return time.Now() }, Prepare: func(context.Context, emptyrecovery.PrepareCommand) (*emptyrecovery.PrepareResult, error) {
		t.Fatal("refused input reached the service")
		return nil, nil
	}}
	var diagnostics bytes.Buffer
	for name, c := range map[string]struct {
		args      []string
		installed bool
	}{
		"invalid flags":          {flags(devRoot)[:8], false},
		"installed root for Dev": {flags(installedRoot), false},
		"Dev root for installed": {flags(devRoot), true},
		"other namespace":        {flags("/private/tmp/Farol/farol-state/go-core"), false},
	} {
		reads = 0
		if code := RunPrepare(d, c.args, untouched{t}, untouched{t}, &diagnostics, c.installed); code != 2 || reads != 1 || diagnostics.Len() != 0 {
			t.Fatalf("%s: exit %d after %d clock reads, %q", name, code, reads, diagnostics.String())
		}
	}
}

func TestPrepareRefusesASelectionOfTheOtherCommand(t *testing.T) {
	d := Dependencies{BuildID: build, Now: time.Now, Prepare: func(context.Context, emptyrecovery.PrepareCommand) (*emptyrecovery.PrepareResult, error) {
		t.Fatal("refused selection reached the service")
		return nil, nil
	}}
	var read, write time.Time
	cases := map[string]struct {
		stdin     string
		installed bool
	}{
		"installed selection for Dev":   {`{"InstalledEmpty":true}` + "\n", false},
		"Dev selection for installed":   {`{}` + "\n", true},
		"both installed modes":          {`{"InstalledEmpty":true,"InstalledPreserved":true}` + "\n", true},
		"no newline":                    {`{}`, false},
		"alias":                         {`{"ownerID":"x"}` + "\n", false},
		"profile in the selection":      {`{"Profile":{"Root":"/p"}}` + "\n", false},
		"installed with an interrupted": {`{"InstalledEmpty":true,"Interrupted":{"OriginalHandoffID":"h","ExpectedACKDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}}` + "\n", true},
	}
	for name, raw := range malformedSelections(selectionDigests) {
		cases[name] = struct {
			stdin     string
			installed bool
		}{raw + "\n", false}
	}
	for name, c := range cases {
		root := devRoot
		if c.installed {
			root = installedRoot
		}
		out := &stream{Buffer: &bytes.Buffer{}, read: &read, write: &write}
		var diagnostics bytes.Buffer
		if code := RunPrepare(d, flags(root), &stream{Buffer: bytes.NewBufferString(c.stdin), read: &read, write: &write}, out, &diagnostics, c.installed); code != 2 || out.Len() != 0 || diagnostics.Len() != 0 {
			t.Errorf("%s: exit %d, %q, %q", name, code, out.String(), diagnostics.String())
		}
	}
}

func TestPreparePublishesReadsTheExactAcknowledgementAndAcknowledges(t *testing.T) {
	out := &stream{Buffer: &bytes.Buffer{}}
	now := time.Now()
	code, diagnostics, host, err := run(t, "{}\n"+ackLine(t, prepared), out, now)
	if code != 0 || diagnostics != "" || err != nil || host != prepared {
		t.Fatalf("Prepare = %d, %q, %+v, %v", code, diagnostics, host, err)
	}
	publication, _ := json.Marshal(prepared)
	want := `{"schema":"farol-empty-recovery-prepared/1","buildId":"build-1","publication":` + string(publication) + "}\n" +
		`{"schema":"farol-empty-recovery-acknowledged/1","buildId":"build-1","acknowledgement":{"handoffId":"handoff","receiptDigest":"07","ackDigest":"09"}}` + "\n"
	if out.String() != want {
		t.Fatalf("output\n got %s\nwant %s", out.String(), want)
	}
}

func TestPrepareReturnsTheHostsPublicationOrUnknown(t *testing.T) {
	crossed := prepared
	crossed.HandoffID = "other"
	cases := map[string]struct {
		stdin string
		host  port.HandoffPublication
		err   error
	}{
		"crossed":       {"{}\n" + ackLine(t, crossed), crossed, nil},
		"eof":           {"{}\n", port.HandoffPublication{}, handoff.Unknown},
		"no newline":    {"{}\n" + strings.TrimSuffix(ackLine(t, prepared), "\n"), port.HandoffPublication{}, handoff.Unknown},
		"alias":         {"{}\n" + strings.Replace(ackLine(t, prepared), `"Publication"`, `"publication"`, 1), port.HandoffPublication{}, handoff.Unknown},
		"unknown field": {"{}\n" + strings.Replace(ackLine(t, prepared), `{"Publication"`, `{"Other":1,"Publication"`, 1), port.HandoffPublication{}, handoff.Unknown},
		"not json":      {"{}\nnot json\n", port.HandoffPublication{}, handoff.Unknown},
		"oversize":      {"{}\n" + `{"Publication":{"HandoffID":"` + strings.Repeat("x", 4096) + `"}}` + "\n", port.HandoffPublication{}, handoff.Unknown},
	}
	// A receipt digest that is not exactly 32 bytes is never the publication's.
	exact := `"ReceiptDigest":` + digest(prepared.ReceiptDigest)
	for name, malformed := range malformedDigests(prepared.ReceiptDigest) {
		line := ackLine(t, prepared)
		if !strings.Contains(line, exact) {
			t.Fatal("receipt digest encoding changed")
		}
		cases["receipt "+name] = struct {
			stdin string
			host  port.HandoffPublication
			err   error
		}{"{}\n" + strings.Replace(line, exact, `"ReceiptDigest":`+malformed, 1), port.HandoffPublication{}, handoff.Unknown}
	}
	for name, c := range cases {
		out := &stream{Buffer: &bytes.Buffer{}}
		code, diagnostics, host, err := run(t, c.stdin, out, time.Now())
		if code != 1 || diagnostics != "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n" || host != c.host || err != c.err || strings.Count(out.String(), "\n") != 1 {
			t.Errorf("%s: exit %d, %q, host %+v, %v, output %q", name, code, diagnostics, host, err, out.String())
		}
	}
}

func TestPrepareDeliveryFailures(t *testing.T) {
	// A failed publication write is the host's error; the ACK is never read.
	out := &stream{Buffer: &bytes.Buffer{}, fail: 1}
	code, diagnostics, _, err := run(t, "{}\n"+ackLine(t, prepared), out, time.Now())
	if code != 1 || diagnostics != "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n" || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("publication write = %d, %q, %v", code, diagnostics, err)
	}
	// A failed final line exits 1 with no diagnostic: the ACK is durable.
	out = &stream{Buffer: &bytes.Buffer{}, fail: 2}
	if code, diagnostics, _, err := run(t, "{}\n"+ackLine(t, prepared), out, time.Now()); code != 1 || diagnostics != "" || err != nil {
		t.Fatalf("final line = %d, %q, %v", code, diagnostics, err)
	}
	// An expired deadline is never a delivered preparation.
	out = &stream{Buffer: &bytes.Buffer{}}
	var read, write time.Time
	in := &stream{Buffer: bytes.NewBufferString("{}\n"), read: &read, write: &write}
	out.read, out.write = &read, &write
	var diag bytes.Buffer
	d := Dependencies{BuildID: build, Now: func() time.Time { return time.Unix(0, 0) }, Prepare: func(context.Context, emptyrecovery.PrepareCommand) (*emptyrecovery.PrepareResult, error) {
		return &emptyrecovery.PrepareResult{}, nil
	}}
	if code := RunPrepare(d, flags(devRoot), in, out, &diag, false); code != 1 || diag.String() != "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n" || out.Len() != 0 {
		t.Fatalf("expired = %d, %q, %q", code, diag.String(), out.String())
	}
}

func TestPrepareCommandsAreDistinct(t *testing.T) {
	d := Dependencies{BuildID: build, Now: time.Now}
	if NewPrepare(d).Name != "prepare-empty-recovery" || NewPrepareInstalled(d).Name != "prepare-installed-empty-recovery" {
		t.Fatal("names changed")
	}
	if NewPrepare(d).Run(flags(installedRoot), nil, nil, io.Discard) != 2 || NewPrepareInstalled(d).Run(flags(devRoot), nil, nil, io.Discard) != 2 {
		t.Fatal("a command accepted the other namespace")
	}
}

// rootOwned is a publication whose parent and Chat roots are owned by uid 0,
// so its OwnerUID fields equal their zero value.
var rootOwned = port.HandoffPublication{Binding: port.HandoffBinding{ProfileID: "p1", BackendGeneration: "next", BuildID: build, HostLifetimeID: "host", ChildLaunchID: "child", ParentRoot: port.JournalRoot{Device: 1, Inode: 2}, ChatRoot: port.JournalRoot{Device: 1, Inode: 3}}, HandoffID: "handoff", ReceiptDigest: [32]byte{7}}

func TestPrepareAcknowledgesARootOwnedPublicationOnlyWithItsOwner(t *testing.T) {
	exact := ackLine(t, rootOwned)
	out := &stream{Buffer: &bytes.Buffer{}}
	if code, diagnostics, host, err := runPublication(t, rootOwned, "{}\n"+exact, out, time.Now()); code != 0 || diagnostics != "" || err != nil || host != rootOwned || strings.Count(out.String(), "\n") != 2 {
		t.Fatalf("explicit zero owner: exit %d, %q, %+v, %v", code, diagnostics, host, err)
	}
	// An omitted or null field decodes as zero, which is this publication's
	// owner; the host frame is still incomplete and never acknowledged.
	for _, root := range []string{"ParentRoot", "ChatRoot"} {
		field := `"` + root + `":{"Device":1,"Inode":`
		at := strings.Index(exact, field)
		owner := strings.Index(exact[at:], `,"OwnerUID":0}`)
		if at < 0 || owner < 0 {
			t.Fatal("owner encoding changed", root)
		}
		owner += at
		for name, replacement := range map[string]string{"omitted": "}", "null": `,"OwnerUID":null}`} {
			line := exact[:owner] + replacement + exact[owner+len(`,"OwnerUID":0}`):]
			out := &stream{Buffer: &bytes.Buffer{}}
			code, diagnostics, host, err := runPublication(t, rootOwned, "{}\n"+line, out, time.Now())
			if code != 1 || diagnostics != "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n" || host != (port.HandoffPublication{}) || err != handoff.Unknown || strings.Count(out.String(), "\n") != 1 {
				t.Errorf("%s %s OwnerUID: exit %d, %q, host %+v, %v, output %q", name, root, code, diagnostics, host, err, out.String())
			}
		}
	}
}
